package httpui

import (
	"encoding/json/v2"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/local"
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
	var preview app.ChatPreview
	previewInput := func(status int) string {
		body, e := json.Marshal(q)
		if e != nil {
			t.Fatal(e)
		}
		r := request("POST", "/api/chat/preview", string(body), token)
		r.Header.Set("X-Zhinian-Chat", id)
		r.Header.Set("X-Zhinian-Upload", temp.ID)
		w := serve(s, r)
		if w.Code != status {
			t.Fatalf("预览期望 %d 得到 %d", status, w.Code)
		}
		if status == 200 && json.Unmarshal(w.Body.Bytes(), &preview) != nil {
			t.Fatal("预览格式错误")
		}
		return w.Body.String()
	}
	prepare("3")
	previewInput(200)
	previewInput(403)
	if len(preview.Messages) != 2 {
		t.Fatal("空白会话不得附带上文")
	}
	prepare("5")
	q["messages"] = preview.Messages
	if strings.Contains(previewInput(400), "合成私有") {
		t.Fatal("错误回显了原消息")
	}
	delete(q, "messages")
	delete(q, "revision")
	prepare("6")
	previewInput(400)
	q["revision"] = 0
	prepare("4")
	q["question"] = strings.Repeat("超", 5000)
	previewInput(413)
}

// 撤权或伪造临时许可后，连正文的第一个字节也不能交给业务入口。
func TestChatIntakeBeforeBody(t *testing.T) {
	s, token := chatServer(t)
	var id string
	archiveAPI(t, s, token, "chat/new", basis(t, s, token, "1"), 200, &id)
	archiveAPI(t, s, token, "chat/read", app.ChatRead{Decision: basis(t, s, token, "2"), Session: id}, 200, nil)
	var grant struct {
		ID string `json:"id"`
	}
	archiveAPI(t, s, token, "chat/input", app.ChatRead{Decision: basis(t, s, token, "3"), Session: id}, 200, &grant)
	check := func(path, g string) {
		r := request("POST", "/api/chat/"+path, "{}", token)
		r.Header.Set("X-Zhinian-Upload", g)
		r.Header.Set("X-Zhinian-Chat", id)
		if path == "send" {
			r.Header.Set("X-Zhinian-Preview", strings.Repeat("a", 64))
		}
		body := strings.NewReader("合成保密输入")
		r.Body = io.NopCloser(body)
		w := serve(s, r)
		if w.Code != 403 || body.Len() != len("合成保密输入") {
			t.Fatal("先读体后判权", path, w.Code, body.Len())
		}
	}
	check("send", grant.ID)
	check("preview", "G"+strings.Repeat("a", 64))
	if _, err := s.App.Revoke(t.Context(), app.RevokeCommand{Decision: basis(t, s, token, "4"), Grant: grant.ID}); err != nil {
		t.Fatal(err)
	}
	check("preview", grant.ID)
	check("send", grant.ID)
}

func TestChatDictionaryLocalOnly(t *testing.T) {
	s, token := chatServer(t)
	var id string
	archiveAPI(t, s, token, "chat/new", basis(t, s, token, "1"), 200, &id)
	archiveAPI(t, s, token, "chat/read", app.ChatRead{Decision: basis(t, s, token, "2"), Session: id}, 200, nil)
	var permit string
	start := basis(t, s, token, "3")
	archiveAPI(t, s, token, "chat/local", map[string]any{"session": id, "head": map[string]any{"identity": start.ExpectedIdentity, "revision": start.ExpectedRevision}}, 200, &permit)
	raw, _ := json.Marshal(app.DictionaryQuestion{Session: id, Intake: permit, Text: "查看词典"})
	lookup := func() *http.Request {
		r := request("POST", "/api/chat/dictionary", string(raw), token)
		r.Header.Set("X-Zhinian-Chat", id)
		r.Header.Set("X-Zhinian-Upload", permit)
		return r
	}
	w := serve(s, lookup())
	var v app.DictionaryView
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.Status != "absent" || v.Check == "" {
		t.Fatal("空白会话应能在本机查词典", w.Code)
	}
	if serve(s, lookup()).Code != 403 {
		t.Fatal("不能重复接收")
	}
	check := map[string]string{"session": id, "check": v.Check}
	archiveAPI(t, s, token, "chat/recheck", check, 200, nil)
	check["text"] = "夹带本句"
	archiveAPI(t, s, token, "chat/recheck", check, 400, nil)
	var jobs app.ChatJobs
	archiveAPI(t, s, token, "chat/jobs", nil, 200, &jobs)
	if jobs.Gap || len(jobs.Jobs) != 0 || jobs.Overall.Count != 0 {
		t.Fatal("查词不得请求模型")
	}
}
