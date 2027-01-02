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
	// Mode 为空沿用固定演示，local 只预览，isolated 使用本机接收端，live 每次须按当前接收方批准派发。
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

// ChatHome 只根据启动时确定的正式模式选择首页，不查询账号或授予外发能力。
func (a *App) ChatHome() bool { return a.service != nil }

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

// ErrKeyInput 不回显表单输入或系统诊断。
var ErrKeyInput = errors.New("未完成录入，请核对凭据类型和格式")

// ErrKeyProtection 表示本机保护失败，调用者须刷新状态，不得自动降级。
var ErrKeyProtection = local.ErrProtection

// EnterModelKey 仅接受本机表单的单槽输入。正式实例始终使用当前用户保护。
// 输入不进入配置、命令回执、日志或任务，重试前须重新核对当前版本并重新录入。
func (a *App) EnterModelKey(ctx context.Context, c KeyChange, text string) (ModelAccess, error) {
	if c.Action != "protect" && c.Action != "memory" {
		return ModelAccess{}, ErrInvalid
	}
	if a.trial != nil || a.imeDemo || c.Live != (a.service != nil) || c.Live && c.Action != "protect" {
		return ModelAccess{}, ErrDenied
	}
	var input local.KeyInput
	var ok bool
	if c.Live {
		input, ok = local.ParseServiceKey(text)
	} else {
		input, ok = local.ParseKey(text, false)
	}
	if !ok {
		return ModelAccess{}, ErrKeyInput
	}
	return a.changeModelKey(ctx, c, input)
}

// ChangeModelKey 只处理移除和测试装配生成的合成凭据。正式程序的录入统一走 EnterModelKey。
func (a *App) ChangeModelKey(ctx context.Context, c KeyChange) (ModelAccess, error) {
	var input local.KeyInput
	if c.Action != "remove" {
		switch {
		case a.trial != nil:
			input = local.TrialKey()
		case a.service != nil && testing.Testing():
			// 仅供 Go 测试在无 Windows 保护的主机装配回环样本。工作台不能触发。
			input = local.ServiceTestKey()
		default:
			return ModelAccess{}, ErrDenied
		}
	}
	return a.changeModelKey(ctx, c, input)
}

func (a *App) changeModelKey(ctx context.Context, c KeyChange, input local.KeyInput) (ModelAccess, error) {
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
	// 设置和凭据可能在填写期间被另一页更换。最终写入仍由 model 在提交锁内复查。
	_, err = model.SetKey(ctx, a.data, c, input)
	// 例如自定义服务支持的长度超过预设上限。提交前明确拒绝的输入没有改变原槽，不能打断另一页等候的回答。
	if errors.Is(err, model.ErrInvalid) {
		return ModelAccess{}, ErrInvalid
	}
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
	if s.Profiles.Global.Service() {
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

// NewWindows 在普通 Windows 程序中启用按接收方核对的 HTTPS 出口，设置本身不授权派发。
// 测试与非 Windows 进程没有该出口，仍可预览和办理本机业务。
func NewWindows(data *local.Data) *App {
	return NewDeepSeek(data, model.WindowsService())
}

// NewDeepSeek 用已独占的数据根和受限 HTTPS 出口装配普通实例。没有出口时只允许本地预览。
func NewDeepSeek(data *local.Data, service *model.Official) *App {
	a := New(data)
	a.service = service
	return a
}
