package model

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

const deepSeekEndpoint = "https://api.deepseek.com/chat/completions"

// DeepSeek 核对协议和官方固定端点。上下文与输出允许向下收紧，仍须通过本次请求的本机字节限制。
func (p Profile) DeepSeek() bool {
	return !p.Custom && p.valid() && p.Provider == "DeepSeek" && p.Endpoint == deepSeekEndpoint && (p.Name == "deepseek-flash" || p.Name == "deepseek-v4-pro") && p.ContextTokens <= 1000000 && p.OutputTokens <= 384000 && !secretAlias(p.Account)
}

// 普通设置只接收别名。显式拦截常见误粘，字符规则不能代替用户保密。
func secretAlias(name string) bool {
	s := strings.ToLower(name)
	return strings.HasPrefix(s, "sk-") || strings.HasPrefix(s, "zhinian-offline-") || strings.HasPrefix(s, "bearer ")
}

// Service 只接受官方预设或明确选择的自定义服务。语法检查不联网，也不保证该主机可信或接口兼容。
func (p Profile) Service() bool {
	if !p.Custom {
		return p.DeepSeek()
	}
	if !p.valid() || strings.EqualFold(p.Provider, "DeepSeek") || secretAlias(p.Provider) || secretAlias(p.Account) || DisplayName(p.Name) != p.Name {
		return false
	}
	// 自定义要求完整域名和路径，排除试用示例、回环字面地址和常见的误粘密钥。
	u, err := url.Parse(p.Endpoint)
	if err != nil || len(u.Path) < 2 {
		return false
	}
	host := strings.ToLower(u.Hostname())
	last := strings.LastIndexByte(host, '.')
	if last < 0 || host[last+1] < 'a' || host[last+1] > 'z' || strings.HasSuffix(host, ".invalid") || strings.HasSuffix(host, ".localhost") {
		return false
	}
	for part := range strings.SplitSeq(host, ".") {
		if secretAlias(part) {
			return false
		}
	}
	for part := range strings.SplitSeq(u.Path, "/") {
		if secretAlias(part) {
			return false
		}
	}
	return true
}

// 旧版仅用于预览的 .invalid 示例继续可保存，和有协议的配置整组互斥。
// 读旧配置仍沿用原语法，不得据此获得传输能力。
func (c Profiles) selectable() bool {
	offline := func(p Profile) bool {
		u, err := url.Parse(p.Endpoint)
		return !p.Custom && err == nil && strings.HasSuffix(u.Hostname(), ".invalid") && p.Provider != "DeepSeek" && !secretAlias(p.Account) && DisplayName(p.Name) == p.Name && !secretAlias(p.Provider)
	}
	if c.Global.Service() {
		return c.Dictionary == nil || c.Dictionary.Service()
	}
	return offline(c.Global) && (c.Dictionary == nil || offline(*c.Dictionary))
}

// 自定义按服务商、端点、协议和账号隔离。模型名与上限可在同一账号下调整，预设沿用旧绑定。
func (p Profile) accountID() string {
	if p.Custom {
		return hashBytes([]byte(strings.Join([]string{"custom-v1", p.Provider, p.Endpoint, p.Protocol, p.Account}, "\x00")))
	}
	return hashBytes([]byte("deepseek-v1\x00" + p.Endpoint + "\x00" + p.Account))
}

// KeyChange 指定一个已核对的凭据槽。输入值单独传递，不随操作命令返回。
type KeyChange struct {
	// Live 必须与当前实例一致。旧页面只能操作预览或本机试用的槽。
	Live bool `json:"live,omitzero"`
	// Revision 为用户开始操作时的设置修订。
	Revision uint64 `json:"revision"`
	// Slot 为 global 或 dictionary。词典专用凭据与全局独立。
	Slot string `json:"slot"`
	// Expected 为用户看过的随机版本，首次为空。
	Expected string `json:"expected"`
	// Action 为 memory、protect 或 remove，不能自动降级。
	Action string `json:"action"`
}

// Keys 只返回状态和防止旧页面覆盖的随机版本。更换接收方后仍可明确移除原槽。
type Keys struct {
	// Revision 须与页面的设置修订一致，零表示未设置。
	Revision uint64 `json:"revision"`
	// Global 只对应全局设置。
	Global local.KeyState `json:"global"`
	// Dictionary 独立于全局，停用专用设置不会改用这个槽。
	Dictionary local.KeyState `json:"dictionary"`
}

func (s Settings) slot(name string) Profile {
	if s.Profiles != nil {
		if name == "global" {
			return s.Profiles.Global
		}
		if name == "dictionary" && s.Profiles.Dictionary != nil {
			return *s.Profiles.Dictionary
		}
	}
	return Profile{}
}

// KeyStatus 在同一提交锁内查询设置与两个槽，不读取明文，不验证平台账号。
func KeyStatus(d *local.Data) (Keys, error) {
	return keyStatus(d, false)
}

// 正式与合成凭据使用不同的快照和 DPAPI 内部绑定，换模式不复用原槽。
func keySlot(slot string, live bool) string {
	if live {
		return "api-" + slot
	}
	return slot
}

func keyStatus(d *local.Data, live bool) (Keys, error) {
	lock := d.CommitLock()
	lock.Lock()
	defer lock.Unlock()
	s, err := Load(d)
	if err != nil {
		return Keys{}, err
	}
	g, err := d.KeyStatus(keySlot("global", live), s.slot("global").accountID())
	if err != nil {
		return Keys{}, ErrStorage
	}
	w, err := d.KeyStatus(keySlot("dictionary", live), s.slot("dictionary").accountID())
	if err != nil {
		return Keys{}, ErrStorage
	}
	return Keys{Revision: s.Revision, Global: g, Dictionary: w}, nil
}

// SetKey 在当前设置与凭据版本均匹配时提交本机决定。录入发生在锁外，过期时丢弃输入。
func SetKey(ctx context.Context, d *local.Data, c KeyChange, input local.KeyInput) (local.KeyState, error) {
	lock := d.CommitLock()
	lock.Lock()
	defer lock.Unlock()
	s, err := Load(d)
	if err != nil {
		return local.KeyState{}, err
	}
	if s.Revision != c.Revision {
		return local.KeyState{}, ErrConflict
	}
	p := s.slot(c.Slot)
	if c.Slot != "global" && c.Slot != "dictionary" || c.Action != "remove" && (!p.Service() || !p.Custom && !input.FitsPreset()) {
		return local.KeyState{}, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return local.KeyState{}, err
	}
	k, err := d.ChangeKey(keySlot(c.Slot, c.Live), p.accountID(), c.Expected, c.Action, input)
	switch {
	case err == nil:
		return k, nil
	case errors.Is(err, local.ErrRevision):
		return local.KeyState{}, ErrConflict
	case errors.Is(err, local.ErrProtection):
		return local.KeyState{}, local.ErrProtection
	case errors.Is(err, local.ErrDamaged):
		return local.KeyState{}, ErrStorage
	default:
		return local.KeyState{}, ErrInvalid
	}
}

// ResolveDeepSeek 保留固定的 DeepSeek 隔离试验。target 为空时可预览两类服务，正式请求另经 ResolveLive。
func ResolveDeepSeek(d *local.Data, dictionary bool, target string) (Recipient, error) {
	lock := d.CommitLock()
	lock.Lock()
	defer lock.Unlock()
	return resolveService(d, dictionary, target, false)
}

// 预览和传输接管前都从原数据根核对，不能用调用者给出的 profile 代替现行设置。
func resolveService(d *local.Data, dictionary bool, target string, live bool) (Recipient, error) {
	s, err := Load(d)
	if err != nil {
		return Recipient{}, err
	}
	if s.Profiles == nil || !s.Profiles.Global.Service() || !s.Profiles.selectable() {
		return Recipient{}, ErrInvalid
	}
	r := Recipient{Revision: s.Revision, Mode: "local", Override: dictionary && s.Profiles.Dictionary != nil}
	if live {
		if target != "" {
			return Recipient{}, ErrInvalid
		}
		r.Mode = "live"
	} else if target != "" {
		if !digestPattern.MatchString(target) || !s.Profiles.Global.DeepSeek() || s.Profiles.Dictionary != nil && !s.Profiles.Dictionary.DeepSeek() {
			return Recipient{}, ErrInvalid
		}
		r.Mode, r.Target = "isolated", target
	}
	r.Profile = s.slot(r.profileSlot())
	k, err := d.KeyStatus(r.keySlot(), r.Profile.accountID())
	if err != nil {
		return Recipient{}, ErrStorage
	}
	if k.State != "memory" && k.State != "protected" {
		return Recipient{}, ErrInvalid
	}
	r.KeyVersion = k.Version
	return r, nil
}

func (r Recipient) profileSlot() string {
	if r.Override {
		return "dictionary"
	}
	return "global"
}

// 选项槽由用途决定，同名凭据还必须区分正式与试用实例。
func (r Recipient) keySlot() string { return keySlot(r.profileSlot(), r.Mode == "live") }

// ResolveLive 只按正式槽取得用户选择的服务配置，不建立连接。
// dictionary 为真且已指定词典配置时，必须使用整组专用选项和凭据，缺项不回退全局。
func ResolveLive(d *local.Data, dictionary bool) (Recipient, error) {
	lock := d.CommitLock()
	lock.Lock()
	defer lock.Unlock()
	return resolveService(d, dictionary, "", true)
}

// LiveKeyStatus 只读取正式槽的状态和随机版本，不解密。
func LiveKeyStatus(d *local.Data) (Keys, error) { return keyStatus(d, true) }
