package httpui

import (
	"encoding/json/v2"
	"runtime"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/local"
)

// 同一个请求体在正式测试实例只接受合成的 3C 标记。读取配置时不应返回任何片段。
func TestPairedKeyForm(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	const path = "settings/model-key"
	const marker = "ZHINIAN-OFFLINE-3C.form-not-an-api-key"
	change := map[string]any{"slot": "global", "revision": 1, "expected": "", "action": "protect", "live": true, "key": marker}
	check := func(code int) {
		t.Helper()
		if body := archiveAPI(t, s, token, path, change, code, nil); strings.Contains(body, "form-not") {
			t.Fatal("凭据出现在响应中")
		}
	}
	archiveAPI(t, s, "", path, change, 401, nil)
	archiveAPI(t, s, token, path, nil, 405, nil)
	check(403)
	d, err := local.OpenData(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Error(err)
		}
	})
	a, receiver := newReceiver(t, d, "service-first")
	s.App = a
	c := modelCommand()
	base := c["profiles"].(map[string]any)["global"].(map[string]any)
	base["provider"], base["endpoint"], base["name"] = "DeepSeek", "https://api.deepseek.com/chat/completions", "deepseek-flash"
	archiveAPI(t, s, token, "settings/models", c, 200, nil)
	raw, err := json.Marshal(change)
	if err != nil {
		t.Fatal("测试体编码失败")
	}
	r := request("POST", "/api/"+path, string(raw), token)
	r.Header.Set("Origin", "https://untrusted.invalid")
	if w := serve(s, r); w.Code != 403 {
		t.Fatal("未拒绝跨源表单", w.Code)
	}
	for field, value := range change {
		delete(change, field)
		check(400)
		change[field] = nil
		check(400)
		change[field] = value
	}
	for _, bad := range []string{"", "ZHINIAN-OFFLINE-for-preview", marker + " ", marker + "\n", marker + strings.Repeat("x", 120)} {
		change["key"] = bad
		check(400)
	}
	change["key"] = strings.Repeat("x", 5000)
	check(413)
	change["key"] = marker
	change["endpoint"] = "https://invalid.invalid"
	check(400)
	delete(change, "endpoint")
	change["action"] = "memory"
	check(403)
	change["action"] = "remove"
	check(400)
	change["action"] = "protect"
	change["expected"] = "old"
	check(409)
	change["expected"] = ""
	archiveAPI(t, s, token, "settings/credentials", app.KeyChange{Live: true, Slot: "global", Revision: 1, Action: "memory"}, 403, nil)
	var v app.ModelAccess
	state := func() {
		t.Helper()
		v = app.ModelAccess{}
		if body := archiveAPI(t, s, token, "settings/credentials", nil, 200, &v); strings.Contains(body, "form-not") || v.Mode != "live" {
			t.Fatal("状态泄露或模式错误")
		}
		receiver.check(t, 0)
	}
	state()
	if v.Keys.Global.Version != "" {
		t.Fatal("非法操作改变了版本")
	}
	if runtime.GOOS != "windows" {
		check(409)
		state()
		if v.Keys.Global.State != "missing" {
			t.Fatal("缺少本机保护时回退到临时凭据")
		}
		return
	}
	check(200)
	state()
	old := v.Keys.Global.Version
	if v.Keys.Global.State != "protected" || old == "" {
		t.Fatal("没有按当前用户保护")
	}
	check(409)
	change["expected"] = old
	change["key"] = marker + "2"
	check(200)
	state()
	if v.Keys.Global.State != "protected" || v.Keys.Global.Version == old {
		t.Fatal("替换未轮换版本")
	}
	remove := app.KeyChange{Live: true, Slot: "global", Revision: 1, Action: "remove", Expected: old}
	archiveAPI(t, s, token, "settings/credentials", remove, 409, nil)
	remove.Expected = v.Keys.Global.Version
	archiveAPI(t, s, token, "settings/credentials", remove, 200, nil)
	state()
	if v.Keys.Global.State != "missing" {
		t.Fatal("未移除凭据")
	}
}

// 兼容服务可以使用较长的 Bearer 值。保存只改变当前槽，不能扩大预设的输入范围或探测平台。
func TestCustomKeyForm(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	d, err := local.OpenData(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Error(err)
		}
	})
	a, receiver := newReceiver(t, d, "service-first")
	s.App = a
	c := modelCommand()
	profiles := c["profiles"].(map[string]any)
	base := profiles["global"].(map[string]any)
	base["provider"], base["endpoint"], base["name"], base["custom"] = "自定义合成", "https://api.synth.test/v1/chat/completions", "sample/chat:1", true
	profiles["dictionary"] = map[string]any{"provider": "DeepSeek", "account": "合成甲", "name": "deepseek-flash", "endpoint": "https://api.deepseek.com/chat/completions", "protocol": "chat-completions", "contextTokens": 65536, "outputTokens": 2048}
	archiveAPI(t, s, token, "settings/models", c, 200, nil)
	const prefix = "ZHINIAN-OFFLINE-3C.custom-test."
	value := prefix + strings.Repeat("a", 1024-len(prefix))
	cmd := map[string]any{"slot": "global", "revision": 1, "expected": "", "action": "protect", "live": true, "key": value}
	check := func(code int) {
		t.Helper()
		if body := archiveAPI(t, s, token, "settings/model-key", cmd, code, nil); strings.Contains(body, "custom-test") {
			t.Fatal("凭据泄露")
		}
		receiver.check(t, 0)
	}
	for _, raw := range []string{value + "a", value[:512] + "\n", value[:512] + " ", value[:512] + ":"} {
		cmd["key"] = raw
		check(400)
	}
	cmd["key"], cmd["slot"] = value, "dictionary"
	check(400)
	cmd["slot"] = "global"
	if runtime.GOOS == "windows" {
		check(200)
	} else {
		check(409)
	}
}

// 只预览实例即使误收跨模式的输入，也不得把它存到合成槽。
func TestPreviewKeyForm(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	c := modelCommand()
	base := c["profiles"].(map[string]any)["global"].(map[string]any)
	base["provider"], base["endpoint"], base["name"] = "DeepSeek", "https://api.deepseek.com/chat/completions", "deepseek-flash"
	archiveAPI(t, s, token, "settings/models", c, 200, nil)
	const path = "settings/model-key"
	change := map[string]any{"slot": "global", "revision": 1, "expected": "", "action": "memory", "live": false, "key": "ZHINIAN-OFFLINE-3C.other"}
	archiveAPI(t, s, token, path, change, 400, nil)
	change["key"] = "ZHINIAN-OFFLINE-preview-test"
	var v app.ModelAccess
	raw := archiveAPI(t, s, token, path, change, 200, &v)
	if v.Mode != "local" || v.Keys.Global.State != "memory" || strings.Contains(raw, "preview-test") {
		t.Fatal("预览槽或状态错误")
	}
	archiveAPI(t, s, token, path, change, 409, nil)
}
