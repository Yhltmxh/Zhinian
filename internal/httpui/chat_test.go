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

func TestChatDictionaryWorkUsesSeparateDecisionAndSameVersion(t *testing.T) {
	s, token := chatServer(t)
	var id string
	archiveAPI(t, s, token, "chat/new", basis(t, s, token, "1"), 200, &id)
	archiveAPI(t, s, token, "chat/read", app.ChatRead{Decision: basis(t, s, token, "2"), Session: id}, 200, nil)
	start := basis(t, s, token, "3")
	q := map[string]any{"session": id, "head": map[string]any{"identity": start.ExpectedIdentity, "revision": start.ExpectedRevision}}
	post := func(path, grant string, data any, status int, output any) {
		t.Helper()
		raw, _ := json.Marshal(data)
		r := request("POST", "/api/chat/"+path, string(raw), token)
		r.Header.Set("X-Zhinian-Chat", id)
		r.Header.Set("X-Zhinian-Upload", grant)
		w := serve(s, r)
		if w.Code != status {
			t.Fatal(path, w.Code, status)
		}
		if status != 200 && strings.Contains(w.Body.String(), "知年短语") {
			t.Fatal("失败响应含词条")
		}
		if output != nil && json.Unmarshal(w.Body.Bytes(), output) != nil {
			t.Fatal("无法读取响应")
		}
	}
	var read string
	archiveAPI(t, s, token, "chat/local", q, 200, &read)
	var v app.DictionaryView
	post("dictionary", read, app.DictionaryQuestion{Session: id, Intake: read, Text: "新增快捷短语 知年短语 短码 zn"}, 200, &v)
	var intake string
	cmd := app.EditCommand{Decision: start, EditRef: app.EditRef{Session: id}, Check: v.Check, Change: v.Change}
	archiveAPI(t, s, token, "chat/local", q, 200, &read)
	post("change", read, cmd, 403, nil)
	archiveAPI(t, s, token, "chat/edit-input", q, 200, &intake)
	post("dictionary", intake, app.DictionaryQuestion{Session: id, Intake: intake, Text: "查词"}, 403, nil)
	var work app.EditRef
	post("change", intake, cmd, 200, &work)
	post("change", intake, cmd, 403, nil)
	archiveAPI(t, s, token, "chat/edit-input", q, 200, &intake)
	raw, _ := json.Marshal(cmd)
	var bad map[string]any
	json.Unmarshal(raw, &bad)
	bad["origin"] = "伪造"
	post("change", intake, bad, 400, nil)
	var list app.DictionaryEdits
	archiveAPI(t, s, token, "chat/edits", map[string]any{"session": id}, 200, &list)
	if len(list.Items) != 1 || list.Items[0].EditRef != work {
		t.Fatal("未查到同一待办")
	}
	var p app.DictionaryEdit
	archiveAPI(t, s, token, "chat/edit", work, 200, &p)
	if p.After == nil || p.After.Text != "知年短语" || p.Blocked {
		t.Fatal("未交付本机差异")
	}
	var offer app.EditPermit
	archiveAPI(t, s, token, "chat/prepare", app.EditPrepare{EditRef: work, Decision: basis(t, s, token, "4"), Check: p.Check}, 200, &offer)
	save := app.IMESave{Decision: basis(t, s, token, "5"), Grant: offer.Grant, Edit: work, Check: p.Check}
	var done app.IMESaved
	archiveAPI(t, s, token, "ime/save", save, 200, &done)
	if done.Version != 1 {
		t.Fatal("未用原词表保存路径")
	}
	result := archiveAPI(t, s, token, "chat/edit", work, 200, nil)
	if strings.Contains(result, "知年短语") || !strings.Contains(result, "receipt") {
		t.Fatal("未经新版许可泄露正文或缺回执")
	}
	archiveAPI(t, s, token, "chat/review", map[string]any{"choice": "resume", "requestKey": save.RequestKey, "session": id, "review": "非法"}, 400, nil)
}
