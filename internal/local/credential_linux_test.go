package local

import (
	"errors"
	"testing"
)

func TestCredentialProtectionFailsClosed(t *testing.T) {
	root := t.TempDir()
	d := keyData(t, root)
	binding := digest([]byte("试验账号"))
	k, err := d.ChangeKey("global", binding, "", "memory", TrialKey())
	if err != nil {
		t.Fatal(err)
	}
	input := TrialKey()
	if _, err := d.ChangeKey("global", binding, k.Version, "protect", input); !errors.Is(err, ErrProtection) {
		t.Fatal("缺少保护能力必须暂停")
	}
	status, err := d.KeyStatus("global", binding)
	if err != nil || status.State != "missing" || status.Version == k.Version || d.WithKey("global", binding, k.Version, func(string) { t.Fatal("保护失败恢复了原密钥") }) == nil {
		t.Fatal("保护失败后不应继续使用任何凭据")
	}
	if _, err := d.ChangeKey("global", binding, status.Version, "memory", input); err != nil {
		t.Fatal("用户仍可明确选择仅本次使用")
	}
	closeKeyData(t, d)
	noKeyBytes(t, root, input.text)
}
