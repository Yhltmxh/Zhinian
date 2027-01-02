package local

import (
	"errors"
	"strings"
	"testing"
)

// 使用相同 NTFS 临时目录重新取得实例锁，不能用仍驻留的内存值证明 DPAPI 可恢复。
func TestCredentialDPAPIReopen(t *testing.T) {
	root := t.TempDir()
	binding := digest([]byte("甲"))
	input := TrialKey()
	d := keyData(t, root)
	k, err := d.ChangeKey("global", binding, "", "protect", input)
	if err != nil || k.State != "protected" {
		t.Fatal("当前用户保护失败", err)
	}
	old, _, err := d.keyRecord("global", binding)
	if err != nil || old.Sealed == "" {
		t.Fatal("未见受保护的记录")
	}
	closeKeyData(t, d)
	noKeyBytes(t, root, input.text)
	d = keyData(t, root)
	used := 0
	if err := d.WithKey("global", binding, k.Version, func(v string) {
		if v == input.text {
			used++
		}
	}); err != nil || used != 1 {
		t.Fatal("重开未按原引用取用")
	}
	replaced, err := d.ChangeKey("global", binding, k.Version, "protect", TrialKey())
	if err != nil || replaced.Version == k.Version || d.WithKey("global", binding, k.Version, func(string) { used++ }) == nil || used != 1 {
		t.Fatal("同名换钥无效")
	}
	current, _, err := d.keyRecord("global", binding)
	if err != nil || current.Sealed == "" {
		t.Fatal("未保存第二份受保护的凭据")
	}
	if _, err := d.ChangeKey("global", binding, replaced.Version, "remove", KeyInput{}); err != nil {
		t.Fatal(err)
	}
	closeKeyData(t, d)
	noKeyBytes(t, root, old.Sealed)
	noKeyBytes(t, root, current.Sealed)
	d = keyData(t, root)
	defer closeKeyData(t, d)
	if s, err := d.KeyStatus("global", binding); err != nil || s.State != "missing" || d.WithKey("global", binding, replaced.Version, func(string) { used++ }) == nil || used != 1 {
		t.Fatal("移除后重开仍可用")
	}
}

// 在第一代密文已存在时拒绝新一轮保护，核实不会悄悄沿用旧引用或降级到内存。
func TestCredentialDPAPIFailure(t *testing.T) {
	root := t.TempDir()
	binding := digest([]byte("合成乙"))
	input := TrialKey()
	d := keyData(t, root)
	k, err := d.ChangeKey("global", binding, "", "protect", TrialKey())
	if err != nil {
		t.Fatal(err)
	}
	_, err = d.changeKey("global", binding, k.Version, "protect", input, func(string) (string, error) { return "", errUnsafe })
	if !errors.Is(err, ErrProtection) {
		t.Fatal("保护失败没有暂停")
	}
	v, err := d.KeyStatus("global", binding)
	if err != nil || v.State != "missing" || k.Version == v.Version {
		t.Fatal("保护失败时沿用或改存了密钥")
	}
	closeKeyData(t, d)
	noKeyBytes(t, root, input.text)
}

// 正式测试槽只允许专用合成值。工作台不裁剪输入，重启后用原槽和原版本验证。
func TestServiceKeyWindowsForm(t *testing.T) {
	input := ServiceTestKey()
	key, ok := ParseKey(input.text, true)
	if !ok || key != input {
		t.Fatal("未取得完整合成输入")
	}
	limit := input.text + strings.Repeat("v", 120-len(input.text))
	if _, ok := ParseKey(limit, true); !ok {
		t.Fatal("拒绝合成上限输入")
	}
	if _, ok := ParseKey(limit+"X", true); ok {
		t.Fatal("超限输入不能截短")
	}
	if _, ok := ParseKey(TrialKey().text, true); ok {
		t.Fatal("试用值进入正式槽")
	}
	if _, ok := ParseKey(input.text, false); ok {
		t.Fatal("试用槽接受正式输入")
	}
	root := t.TempDir()
	d := keyData(t, root)
	binding := digest([]byte("测试用户"))
	k, err := d.ChangeKey("api-global", binding, "", "protect", key)
	if err != nil || k.State != "protected" {
		t.Fatal("未保护表单输入", err)
	}
	closeKeyData(t, d)
	noKeyBytes(t, root, key.text)
	d = keyData(t, root)
	defer closeKeyData(t, d)
	ok = false
	if err := d.WithKey("api-global", binding, k.Version, func(v string) { ok = v == key.text }); err != nil || !ok {
		t.Fatal("重启未按原引用取用合成值")
	}
	if _, err := d.ChangeKey("api-global", binding, k.Version, "remove", KeyInput{}); err != nil {
		t.Fatal(err)
	}
}
