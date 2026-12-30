package httpui

import (
	"encoding/json/v2"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/local"
)

const submitBody = `{"requestKey":"9c6da17592f54708a3b7466cc511f882","slow":true}`
const cancelBody = `{"requestKey":"1a8d041aa119402b8827f3803ef4d963","expectedRevision":1,"item":1}`

// 与进程一样装配真实持久化入口，不启动循环，以便精确控制当前修订。
func taskServer(t *testing.T, dir string) (*Server, string) {
	t.Helper()
	d, err := local.OpenData(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Error(err)
		}
	})
	var code string
	s := New(host, func(value string) error { code = value; return nil })
	s.App = app.New(d)
	if err := s.PairingCode(); err != nil {
		t.Fatal(err)
	}
	return s, paired(t, s, code)
}

func accepted(t *testing.T, w *httptest.ResponseRecorder, status int) app.Job {
	t.Helper()
	var j app.Job
	if w.Code != status || json.Unmarshal(w.Body.Bytes(), &j, json.RejectUnknownMembers(true)) != nil || j.ID == "" || j.Revision == 0 || len(j.Items) != 3 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("任务响应错误，期望 %d，实际 %d", status, w.Code)
	}
	return j
}

func TestPairedTaskRoundTrip(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	for _, path := range []string{"/api/jobs", "/api/jobs/demo", "/api/jobs/invalid", "/api/jobs/invalid/cancel"} {
		for _, method := range []string{"GET", "POST"} {
			w := serve(s, request(method, path, submitBody, ""))
			if w.Code != 401 {
				t.Fatal("未配对可访问任务", path)
			}
		}
	}
	r := request("POST", "/api/jobs/demo", submitBody, token)
	r.Header.Set("Origin", "null")
	if serve(s, r).Code != 403 {
		t.Fatal("跨站签收")
	}
	w := serve(s, request("GET", "/api/jobs", "", token))
	if w.Code != 200 || w.Body.String() != `{"jobs":[],"isolated":0}` {
		t.Fatalf("未返回空列表或拒绝时接单，状态 %d", w.Code)
	}
	j := accepted(t, serve(s, request("POST", "/api/jobs/demo", submitBody, token)), 202)
	path := "/api/jobs/" + j.ID
	if j.State != "queued" || j.Revision != 1 {
		t.Fatal("签收未返回初始确切状态")
	}
	if w := serve(s, request("POST", "/api/jobs/demo", strings.Replace(submitBody, "true", "false", 1), token)); w.Code != 409 || w.Body.String() != `{"error":"conflict"}` {
		t.Fatal("同键冲突响应异常")
	}
	// 不依赖原页面，另一张票据可以查同一签收、取消单项及核对清单。
	var other string
	s.display = func(code string) error { other = code; return nil }
	if err := s.PairingCode(); err != nil {
		t.Fatal(err)
	}
	token = paired(t, s, other)
	got := accepted(t, serve(s, request("GET", path, "", token)), 200)
	if got.ID != j.ID || got.Revision != 1 {
		t.Fatal("查询改变了修订")
	}
	for range 2 {
		got = accepted(t, serve(s, request("POST", path+"/cancel", cancelBody, token)), 200)
		if got.State != "queued" || got.Items[0].Outcome != "skipped" || got.Revision != 2 {
			t.Fatal("取消重交不一致")
		}
	}
	retry := accepted(t, serve(s, request("POST", "/api/jobs/demo", submitBody, token)), 202)
	if retry.ID != j.ID || retry.Revision != 2 {
		t.Fatal("重复签收丢失进度")
	}
	var list app.JobList
	w = serve(s, request("GET", "/api/jobs", "", token))
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list, json.RejectUnknownMembers(true)) != nil || len(list.Jobs) != 1 || list.Jobs[0].Revision != 2 || list.Isolated != 0 {
		t.Fatal("任务列表混入了输入或漏了进度")
	}
}

func TestTaskRequestRejection(t *testing.T) {
	dir := t.TempDir()
	s, token := taskServer(t, dir)
	j := accepted(t, serve(s, request("POST", "/api/jobs/demo", submitBody, token)), 202)
	path := "/api/jobs/" + j.ID
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"POST", "/api/jobs/demo", strings.Repeat("a", 5000), 413},
		{"POST", "/api/jobs/demo", strings.Replace(submitBody, "true", "null", 1), 400},
		{"POST", path + "/cancel", strings.Replace(cancelBody, `"item":1`, `"item":null,"all":true`, 1), 400},
		{"POST", path + "/cancel", strings.Replace(cancelBody, `"item":1`, `"item":0,"all":true`, 1), 400},
		{"POST", path + "/cancel", strings.Replace(cancelBody, `"item":1`, `"item":1,"all":false`, 1), 400},
		{"POST", "/api/jobs/demo", strings.Replace(submitBody, "true", "true,\"text\":\"隐私\"", 1), 400},
		{"POST", "/api/jobs/demo", strings.Replace(submitBody, "true", "true,\"slow\":false", 1), 400},
		{"POST", path + "/cancel", strings.Replace(cancelBody, `,"item":1`, "", 1), 400},
		{"POST", path + "/cancel", strings.Replace(cancelBody, `"item":1`, `"item":null`, 1), 400},
		{"POST", path + "/cancel", strings.Replace(cancelBody, `"item":1`, `"all":true,"item":1`, 1), 400},
		{"POST", path + "/cancel", strings.Replace(cancelBody, "Revision\":1", "Revision\":9", 1), 409},
		{"GET", path + "/cancel", "", 404}, {"GET", "/api/jobs/invalid", "", 404}, {"POST", path, submitBody, 404},
	} {
		w := serve(s, request(tc.method, tc.path, tc.body, token))
		if w.Code != tc.status || strings.Contains(w.Body.String(), "隐私") || strings.Contains(w.Body.String(), j.ID) {
			t.Errorf("%s 应拒绝，期望 %d 得到 %d", tc.method, tc.status, w.Code)
		}
	}
	if got := accepted(t, serve(s, request("GET", path, "", token)), 200); got.Revision != 1 {
		t.Fatal("拒绝仍取消")
	}
	if err := os.WriteFile(filepath.Join(dir, "private", "tasks", j.ID, "1.json"), []byte("私有原文"), 0600); err != nil {
		t.Fatal(err)
	}
	w := serve(s, request("GET", path, "", token))
	if w.Code != 409 || w.Body.String() != `{"error":"isolated"}` {
		t.Fatal("损坏记录未安全隔离")
	}
	w = serve(s, request("GET", "/api/jobs", "", token))
	if w.Code != 200 || w.Body.String() != `{"jobs":[],"isolated":1}` {
		t.Fatal("清单未提示隔离数量")
	}
}

type delayedBody struct {
	*strings.Reader
	advance func()
}

// Read 在首次读取时模拟配对失效。
func (b delayedBody) Read(p []byte) (int, error) {
	b.advance()
	return b.Reader.Read(p)
}

// Close 无外部句柄，正文只来自内存。
func (b delayedBody) Close() error { return nil }

func TestSessionLostDuringSubmission(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	r := request("POST", "/api/jobs/demo", submitBody, token)
	now := time.Now()
	r.Body = delayedBody{strings.NewReader(submitBody), func() { s.now = func() time.Time { return now.Add(time.Hour) } }}
	if w := serve(s, r); w.Code != 401 {
		t.Fatal("解码完成时会话已过期仍能提交", w.Code)
	}
	if list, err := s.App.Jobs(); err != nil || len(list.Jobs) != 0 {
		t.Fatal("会话失效仍接单")
	}
}

func TestExplicitStopFromGoCommand(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	j := accepted(t, serve(s, request("POST", "/api/jobs/demo", submitBody, token)), 202)
	body, err := json.Marshal(app.CancelCommand{RequestKey: "1a8d041aa119402b8827f3803ef4d963", ExpectedRevision: j.Revision, All: true})
	if err != nil || strings.Contains(string(body), `"item"`) {
		t.Fatal("整批命令不得携带单项目标", err)
	}
	got := accepted(t, serve(s, request("POST", "/api/jobs/"+j.ID+"/cancel", string(body), token)), 200)
	if got.State != "cancelled" || got.Revision != 2 {
		t.Fatal("明确停止整批没有生效")
	}
}

func TestStopRefusesTaskCommands(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	j := accepted(t, serve(s, request("POST", "/api/jobs/demo", submitBody, token)), 202)
	s.App.Stop()
	path := "/api/jobs/" + j.ID
	for _, req := range []struct{ path, body string }{{path + "/cancel", cancelBody}, {"/api/jobs/demo", submitBody}} {
		w := serve(s, request("POST", req.path, req.body, token))
		if w.Code != 503 || w.Body.String() != `{"error":"unavailable"}` {
			t.Fatal("已停服仍接收任务决定")
		}
	}
	if got := accepted(t, serve(s, request("GET", path, "", token)), 200); got.Revision != 1 {
		t.Fatal("停服后改变了进度")
	}
	s.App = nil
	if w := serve(s, request("GET", path, "", token)); w.Code != 503 {
		t.Fatal("未装配业务入口时仍可访问任务")
	}
}
