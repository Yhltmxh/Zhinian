package httpui

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

// 走实际的会话校验与命令入口，不打印令牌、决定、选项和原话。
func archiveAPI(t *testing.T, s *Server, token, path string, body any, status int, dst any) string {
	t.Helper()
	method := "GET"
	var data []byte
	if body != nil {
		method = "POST"
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal("测试请求序列化失败")
		}
		data = b
	}
	w := serve(s, request(method, "/api/"+path, string(data), token))
	if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s 期望 %d 得到 %d", method, status, w.Code)
	}
	if dst != nil && json.Unmarshal(w.Body.Bytes(), dst) != nil {
		t.Fatal("返回值格式不符")
	}
	return w.Body.String()
}

func basis(t *testing.T, s *Server, token, key string) app.Decision {
	t.Helper()
	var status struct {
		Head struct {
			Identity string `json:"identity"`
			Revision uint64 `json:"revision"`
		} `json:"head"`
	}
	archiveAPI(t, s, token, "permissions", nil, 200, &status)
	if len(status.Head.Identity) != 64 {
		t.Fatal("缺少策略身份")
	}
	return app.Decision{ExpectedIdentity: status.Head.Identity, ExpectedRevision: status.Head.Revision, RequestKey: strings.Repeat(key, 32)}
}

// 在业务读取完成后的会话复核点撤权，覆盖查出结果和响应移交之间的窗口。
func revokeOnCheck(t *testing.T, s *Server, token, grant string, nth int) app.RevokeCommand {
	t.Helper()
	revoke := app.RevokeCommand{Decision: basis(t, s, token, "a"), Grant: grant}
	s.now = func() time.Time {
		nth--
		if nth == 0 {
			if _, err := s.App.Revoke(t.Context(), revoke); err != nil {
				t.Fatal("未在交付前成功撤销", err)
			}
		}
		return time.Now()
	}
	return revoke
}

func TestPairedArchiveFlow(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		s, token := taskServer(t, t.TempDir())
		worker := make(chan error, 1)
		go func() { worker <- s.App.Run(t.Context()) }()
		synctest.Wait()
		defer func() {
			s.App.Stop()
			if err := <-worker; err != nil {
				t.Fatal("执行循环未收回", err)
			}
		}()
		var p app.Preview
		decision := basis(t, s, token, "1")
		raw := archiveAPI(t, s, token, "imports/examples", decision, 200, &p)
		if len(p.Options) != 3 || p.Invalid != 1 || p.Duplicates != 1 || strings.Contains(raw, "预算还没定") {
			t.Fatal("预检返回正文或统计错误")
		}
		var j app.Job
		save := app.ImportCommand{Decision: basis(t, s, token, "2"), PreviewID: p.ID, Selected: []string{p.Options[0].ID}}
		if raw := archiveAPI(t, s, token, "imports", save, 202, &j); j.Kind != "import" || len(j.Items) != 1 || strings.Contains(raw, p.Options[0].Title) {
			t.Fatal("签收范围或字段不符")
		}
		synctest.Wait()
		var replay app.Job
		archiveAPI(t, s, token, "imports", save, 202, &replay)
		if replay.ID != j.ID || replay.Items[0].Outcome != "done" {
			t.Fatal("重交改变了签收")
		}
		archiveAPI(t, s, token, "imports/examples", decision, 410, nil)
		var list app.Catalog
		if raw := archiveAPI(t, s, token, "archive", nil, 200, &list); len(list.Rows) != 1 || list.Rows[0].State != "locked" || strings.Contains(raw, p.Options[0].Title) {
			t.Fatal("未授权公开了标题或未归档")
		}
		path := "archive/" + list.Rows[0].ID
		archiveAPI(t, s, token, path, nil, 403, nil)
		read := app.ReadCommand{Decision: basis(t, s, token, "3"), Selected: []string{list.Rows[0].ID}}
		var receipt struct {
			ID string `json:"id"`
		}
		archiveAPI(t, s, token, "permissions/read", read, 200, &receipt)
		if raw := archiveAPI(t, s, token, path, nil, 200, nil); !strings.Contains(raw, "预算还没定") || !strings.Contains(raw, "对话.md") || !strings.Contains(raw, `"id":"`+list.Rows[0].ID+`"`) {
			t.Fatal("未返回原话或定位")
		}
		archiveAPI(t, s, token, "jobs/"+j.ID+"/resume", app.ResumeCommand{RequestKey: strings.Repeat("5", 32), ExpectedRevision: j.Revision}, 409, nil)
		revoke := revokeOnCheck(t, s, token, receipt.ID, 2)
		if raw := archiveAPI(t, s, token, path, nil, 403, nil); raw != `{"error":"denied"}` {
			t.Fatal("查得原话后撤权仍交付")
		}
		s.now = time.Now
		archiveAPI(t, s, token, "permissions/revoke", revoke, 200, nil)
		if raw := archiveAPI(t, s, token, path, nil, 403, nil); raw != `{"error":"denied"}` {
			t.Fatal("拒绝时混入业务字段")
		}
		archiveAPI(t, s, token, "archive/"+p.Options[0].ID, nil, 404, nil)
	})
}

func TestArchiveRequestBoundaries(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	defer s.App.Stop()
	for _, path := range []string{"imports/examples", "imports", "permissions", "permissions/revoke", "permissions/read", "permissions/directory", "directories", "directories/scan", "archive", "archive/not-found", "jobs/test/resume"} {
		for _, method := range []string{"GET", "POST"} {
			w := serve(s, request(method, "/api/"+path, "{}", ""))
			if w.Code != 401 {
				t.Fatal("未认证请求越界", path)
			}
		}
	}
	status, err := s.App.Permissions()
	if err != nil {
		t.Fatal(err)
	}
	d := app.Decision{RequestKey: strings.Repeat("2", 32), ExpectedIdentity: status.Head.Identity}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(string(b), `,"expectedRevision":0`, "", 1),
		strings.Replace(string(b), `"expectedRevision":0`, `"expectedRevision":null`, 1),
		strings.Replace(string(b), `"expectedRevision":0`, `"expectedRevision":0,"path":"隐私"`, 1),
		strings.Replace(string(b), `"expectedRevision":0`, `"expectedRevision":0,"expectedRevision":0`, 1),
	} {
		w := serve(s, request("POST", "/api/imports/examples", bad, token))
		if w.Code != 400 || strings.Contains(w.Body.String(), "隐私") {
			t.Fatal("未拒绝无效决定", w.Code)
		}
	}
	if w := serve(s, request("POST", "/api/imports", strings.Repeat("x", 100<<10), token)); w.Code != 413 {
		t.Fatal("未限制清单字节数")
	}
	after, err := s.App.Permissions()
	if err != nil || after.Head != status.Head || len(after.Grants) != 0 {
		t.Fatal("无效请求改变了授权")
	}
	s.now = func() time.Time { return time.Now().Add(time.Hour) }
	archiveAPI(t, s, token, "imports/examples", d, 401, nil)
}

func TestArchiveSessionExpiredDuringRequest(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	defer s.App.Stop()
	decision := basis(t, s, token, "1")
	for _, path := range []string{"imports/examples", "archive", "permissions"} {
		var body any
		if path == "imports/examples" {
			body = decision
		}
		calls := 0
		s.now = func() time.Time {
			calls++
			if calls == 1 {
				return time.Now()
			}
			return time.Now().Add(time.Hour)
		}
		archiveAPI(t, s, token, path, body, 401, nil)
	}
	if status, err := s.App.Permissions(); err != nil || status.Head.Revision != 0 {
		t.Fatal("过期后仍然记录决定")
	}
}

func TestResumeImportFromPage(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		root := t.TempDir()
		s, token := taskServer(t, root)
		var p app.Preview
		archiveAPI(t, s, token, "imports/examples", basis(t, s, token, "1"), 200, &p)
		var j app.Job
		save := app.ImportCommand{Decision: basis(t, s, token, "2"), PreviewID: p.ID, Selected: []string{p.Options[0].ID}}
		archiveAPI(t, s, token, "imports", save, 202, &j)
		away := filepath.Join(root, "paused")
		current := filepath.Join(root, "private", "policy", "local")
		if err := os.Rename(current, away); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- s.App.Run(t.Context()) }()
		synctest.Wait()
		defer func() {
			s.App.Stop()
			if err := <-done; err != nil {
				t.Fatal("执行循环异常", err)
			}
		}()
		path := "jobs/" + j.ID
		var paused app.Job
		archiveAPI(t, s, token, path, nil, 200, &paused)
		if paused.State != "paused" || paused.WaitReason != "policy" {
			t.Fatal("没有公开暂停原因")
		}
		resume := app.ResumeCommand{RequestKey: strings.Repeat("3", 32), ExpectedRevision: paused.Revision}
		archiveAPI(t, s, token, path+"/resume", resume, 503, nil)
		if err := os.Rename(away, current); err != nil {
			t.Fatal(err)
		}
		archiveAPI(t, s, token, path+"/resume", resume, 200, nil)
		synctest.Wait()
		var final app.Job
		archiveAPI(t, s, token, path+"/resume", resume, 200, &final)
		if final.State != "completed" || final.Items[0].Outcome != "done" {
			t.Fatal("续办重交未查回最终结果")
		}
	})
}
