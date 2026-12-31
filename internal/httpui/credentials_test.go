package httpui

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

func TestCredentialControlHasNoBrowserInput(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	const path = "settings/credentials"
	archiveAPI(t, s, "", path, nil, 401, nil)
	var state app.ModelAccess
	archiveAPI(t, s, token, path, nil, 200, &state)
	if state.Mode != "local" || state.Keys.Global.State != "missing" || state.Keys.Dictionary.State != "missing" {
		t.Fatal("错误的初次状态")
	}
	c := modelCommand()
	base := c["profiles"].(map[string]any)["global"].(map[string]any)
	base["provider"], base["endpoint"], base["name"] = "DeepSeek", "https://api.deepseek.com/chat/completions", "deepseek-flash"
	archiveAPI(t, s, token, "settings/models", c, 200, nil)
	change := map[string]any{"slot": "global", "action": "remove", "revision": 1, "expected": ""}
	archiveAPI(t, s, "", path, change, 401, nil)
	for _, field := range []string{"slot", "action", "revision", "expected"} {
		v := change[field]
		delete(change, field)
		archiveAPI(t, s, token, path, change, 400, nil)
		change[field] = v
	}
	for _, field := range []string{"key", "authorization", "value", "endpoint", "target", "mode", "price"} {
		change[field] = "ZHINIAN-OFFLINE-NEVER-RETURN"
		if raw := archiveAPI(t, s, token, path, change, 400, nil); strings.Contains(raw, "NEVER-RETURN") {
			t.Error("回显非法输入")
		}
		delete(change, field)
	}
	change["revision"] = 0
	archiveAPI(t, s, token, path, change, 409, nil)
	archiveAPI(t, s, token, path, nil, 200, &state)
	if state.Keys.Revision != 1 || state.Keys.Global.Version != "" {
		t.Fatal("无效操作改了配置")
	}
}

func TestChatModeRequiredOutsideDemo(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	decision := basis(t, s, token, "1")
	archiveAPI(t, s, token, "chat/new", decision, 403, nil)
	archiveAPI(t, s, token, "chat/new", app.ChatStart{Decision: decision, Mode: "isolated"}, 403, nil)
	var id string
	archiveAPI(t, s, token, "chat/new", app.ChatStart{Decision: decision, Mode: "local"}, 200, &id)
	var list app.Chats
	archiveAPI(t, s, token, "chat/sessions", nil, 200, &list)
	if list.Mode != "local" || list.Simulation || len(list.Sessions) != 1 || list.Sessions[0].ID != id || list.Sessions[0].Read != "" {
		t.Fatal("会话模式或阅读许可错误")
	}
}

type promptWait struct {
	*httptest.ResponseRecorder
	end time.Time
}

func (w *promptWait) SetWriteDeadline(t time.Time) error { w.end = t; return nil }

// 仅录入等待可能超过普通请求的三十秒。使用空设置阻止实际打开窗口。
func TestCredentialPromptDeadline(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	for _, action := range []string{"memory", "protect", "remove"} {
		r := request("POST", "/api/settings/credentials", `{"slot":"global","action":"`+action+`","revision":0,"expected":""}`, token)
		w := &promptWait{ResponseRecorder: httptest.NewRecorder()}
		s.ServeHTTP(w, r)
		end, _ := s.session(r)
		if action == "remove" && !w.end.IsZero() || action != "remove" && (w.end.Before(time.Now().Add(time.Minute)) || w.end.After(end)) {
			t.Fatal("仅本机窗口等待须有独立且受配对约束的答复时限")
		}
	}
}

// 设置中展示平台协议和隐私政策，但加载工作台不应预解析站外地址。
func TestPlatformLinksDoNotPrefetch(t *testing.T) {
	s, _ := taskServer(t, t.TempDir())
	w := serve(s, request("GET", "/", "", ""))
	if w.Code != 200 || w.Header().Get("X-DNS-Prefetch-Control") != "off" {
		t.Fatal("缺少站外链接预取限制")
	}
}
