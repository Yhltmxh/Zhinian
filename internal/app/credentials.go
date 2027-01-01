package app

import (
	"context"
	"errors"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/model"
)

// KeyChange 只允许指定槽、动作、设置修订与看过的凭据版本。
type KeyChange = model.KeyChange

// ModelAccess 给工作台展示本机能力，不确认平台连通性。
type ModelAccess struct {
	// Mode 为空沿用固定演示，local 只预览，isolated 使用本机接收端，live 须逐次批准官方派发。
	Mode string `json:"mode"`
	// Keys 只含配置修订、凭据状态与随机版本。
	Keys model.Keys `json:"keys"`
}

// NewIsolated 仅在测试程序中使用已核准的 HTTPS 回环接收端。工作台没有切换入口。
func NewIsolated(d *local.Data, trial *model.Trial) (*App, error) {
	if d == nil || !digestID.MatchString(trial.Target()) {
		return nil, ErrInvalid
	}
	a := New(d)
	a.trial = trial
	return a, nil
}

// 协议任务共用暂存与恢复，固定回答没有网络接管或跨进程的回答副本。
func (a *App) protocol() bool { return a.trial != nil || a.service != nil }

func (a *App) transport() model.Transport {
	if a.service != nil {
		return a.service
	}
	if a.trial != nil {
		return a.trial
	}
	return nil
}

func (a *App) mode() string {
	if a.service != nil {
		return "live"
	}
	if a.trial != nil {
		return "isolated"
	}
	if a.imeDemo {
		return ""
	}
	return "local"
}

// ModelAccess 查询本机状态，不读取密钥或联系平台。
func (a *App) ModelAccess(ctx context.Context) (ModelAccess, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.modelAccess(ctx)
}

func (a *App) modelAccess(ctx context.Context) (ModelAccess, error) {
	if a.stopped {
		return ModelAccess{}, ErrStopped
	}
	if err := ctx.Err(); err != nil {
		return ModelAccess{}, err
	}
	v := ModelAccess{Mode: a.mode()}
	if v.Mode == "" {
		return v, nil
	}
	status := model.KeyStatus
	if a.service != nil {
		status = model.LiveKeyStatus
	}
	keys, err := status(a.data)
	if err != nil {
		return ModelAccess{}, modelError(err)
	}
	v.Keys = keys
	return v, ctx.Err()
}

// ErrKeyInput 不回显窗口输入或系统诊断。
var ErrKeyInput = errors.New("未完成录入，请核对本机窗口与输入格式，或取消操作")

// ErrKeyProtection 允许页面提示另选仅本次运行或暂停，不能自动切换。
var ErrKeyProtection = local.ErrProtection

// ChangeModelKey 仅在用户明确选择后更改一个槽。录入期间不阻塞其他页面的查询、撤权和停服。
// 窗口关闭后再核对设置与随机版本，其他页面的替换和移除优先。
func (a *App) ChangeModelKey(ctx context.Context, c KeyChange) (ModelAccess, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.imeDemo || c.Live != (a.service != nil) {
		return ModelAccess{}, ErrDenied
	}
	if a.backup != "" {
		return ModelAccess{}, ErrBackingUp
	}
	if c.Slot != "global" && c.Slot != "dictionary" || c.Action != "memory" && c.Action != "protect" && c.Action != "remove" {
		return ModelAccess{}, ErrInvalid
	}
	v, err := a.modelAccess(ctx)
	if err != nil {
		return ModelAccess{}, err
	}
	state := v.Keys.Global
	if c.Slot == "dictionary" {
		state = v.Keys.Dictionary
	}
	if v.Keys.Revision != c.Revision || state.Version != c.Expected {
		return ModelAccess{}, ErrConflict
	}
	var input local.KeyInput
	if c.Action != "remove" {
		settings, e := model.Load(a.data)
		if e != nil {
			return ModelAccess{}, modelError(e)
		}
		p := settings.Profiles
		if p == nil || !p.Global.DeepSeek() || c.Slot == "dictionary" && (p.Dictionary == nil || !p.Dictionary.DeepSeek()) {
			return ModelAccess{}, ErrInvalid
		}
		label := "全局 · " + p.Global.Account
		if c.Slot == "dictionary" {
			label = "词典 · " + p.Dictionary.Account
		}
		if a.trial != nil {
			input = local.TrialKey()
		} else if a.service != nil && testing.Testing() {
			// 测试装配只生成保留前缀的合成值，正式程序不能从测试或浏览器取得认证值。
			input = local.ServiceTestKey()
		} else {
			if a.prompt != nil {
				return ModelAccess{}, ErrConflict
			}
			work, cancel := context.WithCancel(ctx)
			a.prompt = cancel
			a.mu.Unlock()
			prompt := local.PromptKey
			if c.Live {
				prompt = local.PromptServiceKey
				if c.Action == "protect" {
					label = "本机保存 · " + label
				} else {
					label = "仅本次 · " + label
				}
			}
			input, err = prompt(work, label)
			cancel()
			a.mu.Lock()
			a.prompt = nil
			if a.stopped {
				return ModelAccess{}, ErrStopped
			}
			if a.backup != "" {
				return ModelAccess{}, ErrBackingUp
			}
			if err != nil {
				return ModelAccess{}, ErrKeyInput
			}
		}
	}
	_, err = model.SetKey(ctx, a.data, c, input)
	// 本机保护或落盘失败时旧槽也可能已停用。仅中断涉及此槽的在途等待。
	if f := a.inFlight; f.stopTransport != nil && f.recipient.Override == (c.Slot == "dictionary") && f.recipient.KeyVersion == c.Expected {
		f.stopTransport()
	}
	if err != nil {
		return ModelAccess{}, modelError(err)
	}
	return a.modelAccess(ctx)
}

// 旧 .invalid 选项只能核对词条演示清单，不能在新会话内获得模拟发送能力。
func (a *App) resolveModel(dictionary, legacyPreview bool) (model.Recipient, error) {
	s, err := model.Load(a.data)
	if err != nil {
		return model.Recipient{}, err
	}
	if s.Profiles == nil {
		return model.Recipient{}, model.ErrInvalid
	}
	if s.Profiles.Global.DeepSeek() {
		if a.imeDemo {
			return model.Recipient{}, ErrDenied
		}
		if a.service != nil {
			return model.ResolveLive(a.data, dictionary)
		}
		return model.ResolveDeepSeek(a.data, dictionary, a.trial.Target())
	}
	if !a.imeDemo && (!legacyPreview || a.protocol()) {
		return model.Recipient{}, model.ErrInvalid
	}
	if dictionary {
		return a.simulation.Resolve(a.data)
	}
	return a.simulation.ResolveChat(a.data)
}

// NewWindows 在普通 Windows 程序中启用固定出口，配置与每次派发仍须单独确认。
// 测试与非 Windows 进程没有该出口，仍可预览和办理本机业务。
func NewWindows(data *local.Data) *App {
	return NewDeepSeek(data, model.WindowsService())
}

// NewDeepSeek 用已独占的数据根和固定 HTTPS 出口装配普通实例。没有出口时只允许本地预览。
func NewDeepSeek(data *local.Data, service *model.Official) *App {
	a := New(data)
	a.service = service
	return a
}
