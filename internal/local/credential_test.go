package local

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func keyData(t *testing.T, root string) *Data {
	t.Helper()
	d, err := OpenData(root)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func closeKeyData(t *testing.T, d *Data) {
	t.Helper()
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
}

func noKeyBytes(t *testing.T, root, marker string) {
	t.Helper()
	if err := filepath.WalkDir(root, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if len(marker) == 0 || bytes.Contains(b, []byte(marker)) {
			t.Fatal("私有记录或旧代中出现合成密钥")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCredentialMemoryRotationAndRestart(t *testing.T) {
	root := t.TempDir()
	slot, account := "global", digest([]byte("测试甲"))
	d := keyData(t, root)
	input := TrialKey()
	status, err := d.KeyStatus(slot, account)
	if err != nil || status.State != "missing" || status.Version != "" {
		t.Fatal("空白实例应为未配置")
	}
	first, err := d.ChangeKey(slot, account, "", "memory", input)
	if err != nil || first.State != "memory" || !validFingerprint(first.Version) {
		t.Fatal("仅本次合成凭据未生效", err)
	}
	if !strings.HasPrefix(input.text, "ZHINIAN-OFFLINE-") || strings.Contains(fmt.Sprintf("%v %#v", input, input), input.text) {
		t.Fatal("凭据无效或诊断泄密")
	}
	used := 0
	if err := d.WithKey(slot, account, first.Version, func(s string) {
		if s == input.text {
			used++
		}
	}); err != nil || used != 1 {
		t.Fatal("正确账号不能使用原引用")
	}
	for _, bad := range []struct{ slot, binding, version string }{{"dictionary", account, first.Version}, {slot, digest([]byte("乙")), first.Version}, {slot, account, ""}, {slot, account, digest(nil)}} {
		if d.WithKey(bad.slot, bad.binding, bad.version, func(string) { used++ }) == nil || used != 1 {
			t.Fatal("其他配置借用了凭据")
		}
	}
	if _, err = d.ChangeKey(slot, account, "", "memory", TrialKey()); err == nil {
		t.Fatal("旧页面覆盖了同名账号")
	}
	next, err := d.ChangeKey(slot, account, first.Version, "memory", input)
	if err != nil || first.Version == next.Version || d.WithKey(slot, account, first.Version, func(string) { used++ }) == nil {
		t.Fatal("同名重录复活旧批准")
	}
	if _, err := d.ChangeKey(slot, account, next.Version, "memory", KeyInput{text: "INVALID"}); err == nil {
		t.Fatal("允许录入非合成凭据")
	}
	closeKeyData(t, d)
	noKeyBytes(t, root, input.text)
	d = keyData(t, root)
	defer closeKeyData(t, d)
	if v, err := d.KeyStatus(slot, account); err != nil || v.State != "missing" || d.WithKey(slot, account, next.Version, func(string) { used++ }) == nil || used != 1 {
		t.Fatal("重启沿用了内存密钥")
	}
}

func TestCredentialRemovalInvalidatesBothSlots(t *testing.T) {
	root := t.TempDir()
	d := keyData(t, root)
	account := digest([]byte("alias"))
	k, err := d.ChangeKey("dictionary", account, "", "memory", TrialKey())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.ChangeKey("dictionary", account, k.Version, "memory", KeyInput{}); err == nil {
		t.Fatal("空密钥被当作移除")
	}
	v, err := d.ChangeKey("dictionary", account, k.Version, "remove", KeyInput{})
	if err != nil || v.State != "missing" || v.Version == k.Version || d.WithKey("dictionary", account, k.Version, func(string) { t.Fatal("已移除") }) == nil {
		t.Fatal("删除未使引用失效")
	}
	closeKeyData(t, d)
	noKeyBytes(t, root, "ZHINIAN-OFFLINE-")
}
