package httpui

import (
	"strings"
	"testing"
)

func modelCommand() map[string]any {
	return map[string]any{"requestKey": strings.Repeat("c", 32), "expectedRevision": 0, "profiles": map[string]any{
		"global": map[string]any{"provider": "测试平台", "account": "demo-id", "endpoint": "https://example.invalid/v1/chat/completions", "protocol": "chat-completions", "name": "demo-v1", "contextTokens": 8192, "outputTokens": 512}, "dictionary": nil}}
}

func TestModelSettingsStrictAndLocal(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	const path = "settings/models"
	c := modelCommand()
	profiles := c["profiles"].(map[string]any)
	global := profiles["global"].(map[string]any)
	archiveAPI(t, s, "", path, nil, 401, nil)
	archiveAPI(t, s, "", path, c, 401, nil)
	if first := archiveAPI(t, s, token, path, nil, 200, nil); first != `{"revision":0,"profiles":null}` {
		t.Fatal("未配置时必须明确为空")
	}
	for _, field := range []string{"requestKey", "expectedRevision", "profiles"} {
		v := c[field]
		delete(c, field)
		archiveAPI(t, s, token, path, c, 400, nil)
		c[field] = nil
		archiveAPI(t, s, token, path, c, 400, nil)
		c[field] = v
	}
	delete(profiles, "dictionary")
	archiveAPI(t, s, token, path, c, 400, nil)
	profiles["dictionary"] = nil
	for _, field := range []string{"apiKey", "credential", "price", "budget"} {
		global[field] = "DEMO-FORBIDDEN"
		if strings.Contains(archiveAPI(t, s, token, path, c, 400, nil), "DEMO-FORBIDDEN") {
			t.Fatal("回显了非法设置")
		}
		delete(global, field)
	}
	endpoint := global["endpoint"]
	global["endpoint"] = "https://user:DEMO-FORBIDDEN@example.invalid/request"
	if strings.Contains(archiveAPI(t, s, token, path, c, 400, nil), "DEMO-FORBIDDEN") {
		t.Fatal("回显了端点中的凭据")
	}
	global["endpoint"] = endpoint
	saved := archiveAPI(t, s, token, path, c, 200, nil)
	if strings.Contains(saved, "requestKey") || !strings.Contains(saved, `"dictionary":null`) || saved != archiveAPI(t, s, token, path, c, 200, nil) || saved != archiveAPI(t, s, token, path, nil, 200, nil) {
		t.Fatal("配置没有按一次决定保存")
	}
	c["requestKey"] = strings.Repeat("d", 32)
	profiles["dictionary"] = global
	archiveAPI(t, s, token, path, c, 409, nil)
	c["expectedRevision"] = 1
	archiveAPI(t, s, token, path, c, 200, nil)
}
