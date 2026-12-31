package httpui

import (
	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/local"
	"strings"
	"testing"
)

func chatServer(t *testing.T) (*Server, string) {
	t.Helper()
	d, err := local.OpenData(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var code string
	s := New(host, func(value string) error { code = value; return nil })
	s.App = app.NewIMEDemo(d)
	t.Cleanup(func() {
		s.App.Stop()
		if err := d.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := s.PairingCode(); err != nil {
		t.Fatal(err)
	}
	return s, paired(t, s, code)
}

func TestChatReadsOnlyAfterPairingAndPermission(t *testing.T) {
	s, token := chatServer(t)
	archiveAPI(t, s, "", "chat/sessions", nil, 401, nil)
	archiveAPI(t, s, token, "settings/models", modelCommand(), 200, nil)
	var id string
	archiveAPI(t, s, token, "chat/new", basis(t, s, token, "1"), 200, &id)
	open := map[string]any{"session": id}
	archiveAPI(t, s, token, "chat/turns", open, 403, nil)
	archiveAPI(t, s, token, "chat/read", app.ChatRead{Decision: basis(t, s, token, "2"), Session: id}, 200, nil)
	archiveAPI(t, s, token, "chat/turns", open, 200, nil)
	q := map[string]any{"session": id, "revision": 0, "question": "合成私有问题", "history": []string{}}
	archiveAPI(t, s, token, "chat/preview", q, 400, nil)
	var temp struct {
		ID string `json:"id"`
	}
	prepare := func(k string) {
		archiveAPI(t, s, token, "chat/input", app.ChatRead{Decision: basis(t, s, token, k), Session: id}, 200, &temp)
		q["intake"] = temp.ID
	}
	prepare("3")
	var preview app.ChatPreview
	archiveAPI(t, s, token, "chat/preview", q, 200, &preview)
	if len(preview.Messages) != 2 {
		t.Fatal("空白会话不得附带上文")
	}
	q["messages"] = preview.Messages
	if strings.Contains(archiveAPI(t, s, token, "chat/preview", q, 400, nil), "合成私有") {
		t.Fatal("错误回显了原消息")
	}
	delete(q, "messages")
	delete(q, "revision")
	archiveAPI(t, s, token, "chat/preview", q, 400, nil)
	q["revision"] = 0
	prepare("4")
	q["question"] = strings.Repeat("超", 5000)
	archiveAPI(t, s, token, "chat/preview", q, 413, nil)
}
