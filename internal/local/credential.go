package local

import (
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"os"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// ErrProtection 表示本机无法按当前用户安全保存，不允许自行改成仅本次使用。
var ErrProtection = errors.New("本机保护未完成，请核对当前用户和数据目录")

// KeyInput 只在本机持有认证值，不向页面提供可序列化的字段。零值不表示同意移除。
// 选择仅本次运行时，数据根保留此值，直至换钥、移除或关闭。
type KeyInput struct {
	text string
	// extended 只给明确走过长凭据解析的输入，普通槽入口继续要求旧长度。
	extended bool
}

// String 不向诊断提供凭据片段。
func (KeyInput) String() string { return "[已遮蔽]" }

// GoString 同样隐藏详细格式中的凭据。
func (k KeyInput) GoString() string { return k.String() }

// ParseKey 按当前实例校验未经裁剪的本机表单输入。返回值不可回显，格式合格不代表平台可用。
func ParseKey(text string, live bool) (KeyInput, bool) {
	if !validKey(text, live) {
		return KeyInput{}, false
	}
	return KeyInput{text: text}, true
}

// ParseServiceKey 接收正式表单中不同服务的 Bearer 值。调用者在提交锁内按实际接收方复核预设上限。
func ParseServiceKey(text string) (KeyInput, bool) {
	if !serviceBearer(text, testing.Testing()) {
		return KeyInput{}, false
	}
	return KeyInput{text: text, extended: len(text) > 120}, true
}

// FitsPreset 供提交时按已核实的服务复核输入，不能据此推断平台有效性。
func (k KeyInput) FitsPreset() bool { return len(k.text) <= 120 }

// TrialKey 只为本机隔离测试生成一次性合成值，不接收外部密钥。
func TrialKey() KeyInput { return KeyInput{text: "ZHINIAN-OFFLINE-" + rand.Text()} }

// 预览与本机接收端只接受独立合成标记，误粘的真实凭据不能进入试用槽。
var trialPattern = regexp.MustCompile(`^ZHINIAN-OFFLINE-[A-Za-z0-9_-]{4,96}$`)

// ServiceTestKey 仅为测试二进制生成独立的合成值。正式程序无法生成或使用这个前缀。
func ServiceTestKey() KeyInput {
	if !testing.Testing() {
		return KeyInput{}
	}
	return KeyInput{text: "ZHINIAN-OFFLINE-3C." + rand.Text()}
}

// 只做本地输入和认证头边界检查。格式通过不代表平台已接受该账号。
var bearerPattern = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+={0,2}$`)

func validKey(value string, service bool) bool {
	if !service {
		return trialPattern.MatchString(value)
	}
	return serviceFormat(value, testing.Testing())
}

// 试验值沿用已保留的别名前缀，以点号与旧试用槽的语法互斥。
// 普通程序拒绝整个保留前缀，测试进程只接收本轮合成标记。
func serviceFormat(value string, synthetic bool) bool {
	return len(value) <= 120 && serviceBearer(value, synthetic)
}

// 保护和取用层只知道槽类型。正式槽可以保存自定义平台的长凭据，接收方另由 binding 隔离。
func slotKey(slot, value string) bool {
	if strings.HasPrefix(slot, "api-") {
		return serviceBearer(value, testing.Testing())
	}
	return trialPattern.MatchString(value)
}

func serviceBearer(value string, synthetic bool) bool {
	if len(value) < 8 || len(value) > 1024 || !bearerPattern.MatchString(value) {
		return false
	}
	if synthetic {
		return strings.HasPrefix(value, "ZHINIAN-OFFLINE-3C.")
	}
	return !strings.HasPrefix(strings.ToUpper(value), "ZHINIAN-OFFLINE-")
}

// KeyState 只反馈版本和本机状态，不向工作台返回任何密钥片段。
type KeyState struct {
	// State 区分缺失、其他接收方、仅进程有效与当前用户已保护。
	State string `json:"state"`
	// Version 在换钥或停用后失效，空值仅用于从未配置。
	Version string `json:"version"`
}

type memoryKey struct {
	version string
	value   KeyInput
}

type savedKey struct {
	// Version 为此次操作生成的随机引用，不从密钥产生。停用也要更换。
	Version string `json:"version"`
	// Binding 仅为接收方的摘要，移除时为空。
	Binding string `json:"binding"`
	// Sealed 只允许保存当前用户保护的密文，空值不得在重启后恢复。
	Sealed string `json:"sealed"`
}

func (d *Data) keyRecord(slot, binding string) (savedKey, uint64, error) {
	if (slot != "global" && slot != "dictionary" && slot != "api-global" && slot != "api-dictionary") || !validFingerprint(binding) {
		return savedKey{}, 0, errUnsafe
	}
	snap, err := d.ReadSnapshot("secrets", slot)
	if errors.Is(err, os.ErrNotExist) {
		return savedKey{}, 0, nil
	}
	var k savedKey
	if err != nil || json.Unmarshal(snap.Body, &k, json.RejectUnknownMembers(true)) != nil || !validFingerprint(k.Version) || k.Binding != "" && !validFingerprint(k.Binding) || k.Sealed != "" && k.Binding == "" {
		return savedKey{}, 0, ErrDamaged
	}
	return k, snap.Revision, nil
}

// KeyStatus 调用者持有本根的提交锁。状态查询不解密、不返回任何片段。
func (d *Data) KeyStatus(slot, binding string) (KeyState, error) {
	k, _, err := d.keyRecord(slot, binding)
	if err != nil {
		return KeyState{}, err
	}
	state := "missing"
	if m := d.keys[slot]; m != nil && m.version == k.Version {
		state = "memory"
	} else if k.Sealed != "" {
		state = "protected"
	}
	if state != "missing" && k.Binding != binding {
		state = "different"
	}
	return KeyState{state, k.Version}, nil
}

// ChangeKey 在提交锁内比较用户看过的版本。仅明确选择 remove 才移除。
// 先停旧引用，清完两代后才发布新引用。中断或保护失败时旧凭据不能重新生效。
func (d *Data) ChangeKey(slot, binding, expected, action string, input KeyInput) (KeyState, error) {
	return d.changeKey(slot, binding, expected, action, input, protectKey)
}

// 非 Windows 的实例联络替身没有保护能力，不得用于密钥落盘。
func protectKey(raw string) (string, error) {
	if runtime.GOOS != "windows" {
		return "", ErrProtection
	}
	return sealContact(raw)
}

func (d *Data) changeKey(slot, binding, expected, action string, input KeyInput, protect func(string) (string, error)) (KeyState, error) {
	old, rev, err := d.keyRecord(slot, binding)
	if err != nil {
		return KeyState{}, err
	}
	if old.Version != expected {
		return KeyState{}, ErrRevision
	}
	if action == "remove" {
		if input.text != "" || expected == "" {
			return KeyState{}, errUnsafe
		}
	} else if (action != "memory" && action != "protect") || !input.FitsPreset() && !input.extended || !slotKey(slot, input.text) {
		return KeyState{}, errUnsafe
	}
	version := digest([]byte(rand.Text()))
	k := savedKey{Version: version}
	publish := func() error {
		b, e := json.Marshal(k)
		if e != nil {
			return errUnsafe
		}
		next, e := d.SaveSnapshot("secrets", slot, rev, b)
		if e != nil {
			return ErrDamaged
		}
		rev = next.Revision
		return nil
	}
	delete(d.keys, slot)
	// 首代墓碑即为停用点。再覆盖旧槽，避免移除后旧密文留在可读快照中。
	if err = publish(); err != nil {
		return KeyState{}, err
	}
	if rev > 1 {
		if err = publish(); err != nil {
			return KeyState{}, err
		}
	}
	if action == "remove" {
		return KeyState{"missing", version}, nil
	}
	k.Binding = binding
	state := "memory"
	if action == "protect" {
		k.Sealed, err = protect(slot + "|" + binding + "|" + version + "|" + input.text)
		if err != nil || k.Sealed == "" {
			return KeyState{}, ErrProtection
		}
		state = "protected"
	}
	if err = publish(); err != nil {
		return KeyState{}, err
	}
	if action == "memory" {
		if d.keys == nil {
			d.keys = make(map[string]*memoryKey)
		}
		d.keys[slot] = &memoryKey{version, input}
	}
	return KeyState{state, version}, nil
}

// WithKey 只在传输接管前由持有提交锁的执行者调用。回调只复制本次认证值，不做网络等待。
func (d *Data) WithKey(slot, binding, version string, use func(string)) error {
	k, _, err := d.keyRecord(slot, binding)
	if err != nil || version == "" || k.Version != version || k.Binding != binding || use == nil {
		return errUnsafe
	}
	var value string
	if k.Sealed != "" && runtime.GOOS == "windows" {
		// 密文也须绑定原槽、服务、账号和本次版本，拒绝同用户旧密文错配。
		raw, err := unsealContact(k.Sealed)
		v, ok := strings.CutPrefix(raw, slot+"|"+binding+"|"+version+"|")
		if err != nil || !ok {
			return ErrProtection
		}
		value = v
	} else if m := d.keys[slot]; m != nil && m.version == version {
		value = m.value.text
	}
	if !slotKey(slot, value) {
		return errUnsafe
	}
	use(value)
	return nil
}
