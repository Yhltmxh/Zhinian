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

// 用与任何平台账号无关的标记走正式槽。两类槽共用别名也不能替换、接管或移除对方。
func TestServiceKeyNamespaces(t *testing.T) {
	root := t.TempDir()
	d := keyData(t, root)
	binding := digest([]byte("同名合成账号"))
	trial := TrialKey()
	service := ServiceTestKey()
	for _, slot := range []string{"global", "dictionary"} {
		offline, err := d.ChangeKey(slot, binding, "", "memory", trial)
		if err != nil {
			t.Fatal(err)
		}
		api := "api-" + slot
		for _, bad := range []KeyInput{trial, {}, {text: service.text + "\n"}, {text: "Bearer " + service.text}, {text: service.text + strings.Repeat("x", 121-len(service.text))}} {
			if _, err := d.ChangeKey(api, binding, "", "memory", bad); err == nil {
				t.Fatal("不允许合成预览值或不安全的头字段进入正式槽")
			}
		}
		k, err := d.ChangeKey(api, binding, "", "memory", service)
		if err != nil || k.State != "memory" {
			t.Fatal("独立槽无法接收合成的正式窗口输入", err)
		}
		used := 0
		if d.WithKey(api, binding, k.Version, func(value string) {
			if value == service.text {
				used++
			}
		}) != nil || used != 1 {
			t.Fatal("按正式槽与版本取用失败")
		}
		if d.WithKey(slot, binding, k.Version, func(string) { used++ }) == nil || d.WithKey(api, binding, offline.Version, func(string) { used++ }) == nil || used != 1 {
			t.Fatal("版本跨槽生效")
		}
		if _, e := d.ChangeKey(slot, binding, offline.Version, "memory", service); e == nil {
			t.Fatal("本机接收端允许借用正式输入")
		}
		if _, e := d.ChangeKey(slot, binding, offline.Version, "remove", KeyInput{}); e != nil {
			t.Fatal(e)
		}
		if status, e := d.KeyStatus(api, binding); e != nil || status != k {
			t.Fatal("移除试用值改变了正式槽")
		}
	}
	closeKeyData(t, d)
	noKeyBytes(t, root, service.text)
	d = keyData(t, root)
	defer closeKeyData(t, d)
	if k, err := d.KeyStatus("api-global", binding); err != nil || k.State != "missing" {
		t.Fatal("重启后仍在使用临时密钥")
	}
}

func TestCustomKeyBoundary(t *testing.T) {
	d := keyData(t, t.TempDir())
	defer closeKeyData(t, d)
	const prefix = "ZHINIAN-OFFLINE-3C."
	full := prefix + strings.Repeat("x", 1024-len(prefix))
	for _, raw := range []string{full + "a", full[:120] + " ", full[:120] + "\n", TrialKey().text} {
		if _, ok := ParseServiceKey(raw); ok {
			t.Fatal("接受超限、格式错误或其他槽的值")
		}
	}
	key, ok := ParseServiceKey(full)
	if !ok || key.FitsPreset() {
		t.Fatal("未按自定义服务的长度解析")
	}
	const slot = "api-global"
	account := digest([]byte("合成自定义服务"))
	state, err := d.ChangeKey(slot, account, "", "memory", key)
	if err != nil {
		t.Fatal(err)
	}
	used := false
	if err := d.WithKey(slot, account, state.Version, func(text string) { used = text == full }); err != nil || !used {
		t.Fatal("长凭据未完整取用")
	}
}

func TestServiceTokenBoundary(t *testing.T) {
	prefix := "ZHINIAN-OFFLINE-3C."
	full := prefix + strings.Repeat("v", 120-len(prefix))
	if !validKey(full, true) || validKey(full+"z", true) || validKey(full, false) {
		t.Fatal("120 位测试输入应只通过正式测试槽，超限一位应拒绝")
	}
	// 用无效的合成样本覆盖普通程序的格式规则，不在测试中建立正式认证值。
	for _, value := range []string{"ordinary-example.only", strings.Repeat("v", 120)} {
		if !serviceFormat(value, false) || validKey(value, true) {
			t.Fatal("正式程序与试验程序的输入边界不分")
		}
	}
	for _, value := range []string{"", "Bearer sample", "ZHINIAN-OFFLINE-TRIAL", full, "test-only\r", strings.Repeat("v", 121)} {
		if serviceFormat(value, false) {
			t.Fatal("正式程序允许了试用值或不安全输入")
		}
	}
}
