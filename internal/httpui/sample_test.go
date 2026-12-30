package httpui

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

func sampleBody(t *testing.T, s *Server, token string) map[string]any {
	t.Helper()
	d := basis(t, s, token, "1")
	return map[string]any{"expectedRevision": d.ExpectedRevision, "expectedIdentity": d.ExpectedIdentity,
		"mode": "recommend", "count": 5, "keyword": "", "after": "", "before": "", "priority": "", "project": "", "conversation": "", "selected": []any{}, "excluded": []string{}, "check": ""}
}

func TestPairedSampleAndRestrictions(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		s, token := taskServer(t, t.TempDir())
		worker := make(chan error, 1)
		go func() { worker <- s.App.Run(t.Context()) }()
		synctest.Wait()
		defer func() {
			s.App.Stop()
			if err := <-worker; err != nil {
				t.Fatal(err)
			}
		}()
		var p app.Preview
		archiveAPI(t, s, token, "imports/examples", basis(t, s, token, "1"), 200, &p)
		archiveAPI(t, s, token, "imports", app.ImportCommand{Decision: basis(t, s, token, "2"), PreviewID: p.ID, Selected: []string{p.Options[0].ID}}, 202, nil)
		synctest.Wait()
		var cat app.Catalog
		archiveAPI(t, s, token, "archive", nil, 200, &cat)
		id := cat.Rows[0].ID
		var v app.SampleView
		query := sampleBody(t, s, token)
		if raw := archiveAPI(t, s, token, "archive/samples", query, 200, &v); v.Locked != 1 || len(v.Rows) != 0 || strings.Contains(raw, p.Options[0].Title) {
			t.Fatal("未获读权的候选泄密")
		}
		var read struct {
			ID string `json:"id"`
		}
		archiveAPI(t, s, token, "permissions/read", app.ReadCommand{Decision: basis(t, s, token, "3"), Selected: []string{id}}, 200, &read)
		archiveAPI(t, s, token, "archive/samples", query, 409, nil)
		d := basis(t, s, token, "4")
		c := map[string]any{"requestKey": d.RequestKey, "expectedIdentity": d.ExpectedIdentity, "expectedRevision": d.ExpectedRevision, "id": id}
		archiveAPI(t, s, token, "archive/category", c, 400, nil)
		c["project"] = "手动合成项目"
		archiveAPI(t, s, token, "archive/category", c, 400, nil)
		c["domain"] = "讨论"
		archiveAPI(t, s, token, "archive/category", c, 200, nil)
		archiveAPI(t, s, token, "archive/category", c, 200, nil)
		query = sampleBody(t, s, token)
		v = app.SampleView{}
		if raw := archiveAPI(t, s, token, "archive/samples", query, 200, &v); v.Checked || len(v.Items) != 1 || len(v.Rows) != 1 || v.Rows[0].Category.Project != c["project"] || strings.Contains(raw, "预算还没定") {
			t.Fatal("本地样本无效")
		}
		query["mode"] = "manual"
		query["selected"] = []any{map[string]any{"id": id, "level": 2}}
		query["check"] = v.Digest
		archiveAPI(t, s, token, "archive/samples", query, 200, &v)
		if !v.Checked {
			t.Fatal("版本清单未经复核")
		}
		cmd := app.RestrictCommand{Decision: basis(t, s, token, "5"), ID: id, By: "domain"}
		var limit struct {
			ID string `json:"id"`
		}
		archiveAPI(t, s, token, "archive/restrict", cmd, 200, &limit)
		archiveAPI(t, s, token, "archive/samples", query, 409, nil)
		query = sampleBody(t, s, token)
		v = app.SampleView{}
		archiveAPI(t, s, token, "archive/samples", query, 200, &v)
		if len(v.Items) != 0 || v.Rows[0].State != "only" || len(v.Rules) != 1 || v.Rules[0].ID != limit.ID {
			t.Fatal("只归档规则未执行")
		}
		archiveAPI(t, s, token, "archive/remove", app.RemoveRuleCommand{Decision: basis(t, s, token, "6"), Grant: limit.ID}, 200, nil)
		query = sampleBody(t, s, token)
		revokeOnCheck(t, s, token, read.ID, 3)
		if raw := archiveAPI(t, s, token, "archive/samples", query, 403, nil); raw != `{"error":"denied"}` {
			t.Fatal("撤权后交付本地选样")
		}
	})
}

func TestSampleDeliveryAfterEncoding(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		s, token := taskServer(t, dir)
		var p app.Preview
		archiveAPI(t, s, token, "imports/examples", basis(t, s, token, "1"), 200, &p)
		save := app.ImportCommand{Decision: basis(t, s, token, "2"), PreviewID: p.ID, Selected: []string{p.Options[0].ID}}
		archiveAPI(t, s, token, "imports", save, 202, nil)
		worker := make(chan error, 1)
		go func() { worker <- s.App.Run(t.Context()) }()
		synctest.Wait()
		s.App.Stop()
		if err := <-worker; err != nil {
			t.Fatal(err)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		s, token := taskServer(t, dir)
		var cat app.Catalog
		archiveAPI(t, s, token, "archive", nil, 200, &cat)
		if len(cat.Rows) != 1 {
			t.Fatal("初始记录缺失")
		}
		archiveAPI(t, s, token, "permissions/read", app.ReadCommand{Decision: basis(t, s, token, "3"), Selected: []string{cat.Rows[0].ID}}, 200, nil)
		var p app.Preview
		archiveAPI(t, s, token, "imports/examples", basis(t, s, token, "4"), 200, &p)
		save := app.ImportCommand{Decision: basis(t, s, token, "5"), PreviewID: p.ID, Selected: []string{p.Options[1].ID}}
		archiveAPI(t, s, token, "imports", save, 202, nil)
		query := sampleBody(t, s, token)
		var old app.SampleView
		archiveAPI(t, s, token, "archive/samples", query, 200, &old)
		if len(old.Items) != 1 || old.Locked != 0 {
			t.Fatal("签收后基线不符")
		}
		// 第三次会话检查位于编码之后。等新任务提交完毕，再允许发送响应。
		worker := make(chan error, 1)
		checks := 0
		s.now = func() time.Time {
			checks++
			if checks == 3 {
				go func() { worker <- s.App.Run(t.Context()) }()
				synctest.Wait()
			}
			return time.Now()
		}
		defer func() {
			s.App.Stop()
			if checks >= 3 {
				if err := <-worker; err != nil {
					t.Fatal(err)
				}
			}
		}()
		raw := archiveAPI(t, s, token, "archive/samples", query, 409, nil)
		s.now = time.Now
		if checks != 3 || raw != `{"error":"conflict"}` {
			t.Fatal("未在移交时拒绝整份旧清单")
		}
		var fresh app.SampleView
		archiveAPI(t, s, token, "archive/samples", query, 200, &fresh)
		if fresh.Head != old.Head || fresh.Locked != 1 || len(fresh.Items) != 1 {
			t.Fatal("新清单未反映归档变化")
		}
	})
}

func TestSampleRejectionAtBoundary(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	original := sampleBody(t, s, token)
	archiveAPI(t, s, "", "archive/samples", original, 401, nil)
	archiveAPI(t, s, token, "archive/samples", original, 200, nil)
	for field := range original {
		q := sampleBody(t, s, token)
		delete(q, field)
		archiveAPI(t, s, token, "archive/samples", q, 400, nil)
		q[field] = nil
		archiveAPI(t, s, token, "archive/samples", q, 400, nil)
	}
	for _, change := range []map[string]any{
		{"selected": []any{nil}}, {"mode": "manual", "selected": []any{map[string]any{"id": strings.Repeat("a", 64), "level": 2, "step": "summary"}}},
		{"grant": "G" + strings.Repeat("1", 64)}, {"rule": map[string]any{"by": "domain"}}, {"check": "invalid"},
	} {
		q := sampleBody(t, s, token)
		for k, v := range change {
			q[k] = v
		}
		archiveAPI(t, s, token, "archive/samples", q, 400, nil)
	}
	for _, path := range []string{"archive/restrict", "archive/category", "archive/remove"} {
		d := basis(t, s, token, "2")
		bad := map[string]any{"requestKey": d.RequestKey, "expectedRevision": d.ExpectedRevision, "expectedIdentity": d.ExpectedIdentity, "id": strings.Repeat("a", 64), "rule": map[string]string{"key": "client-filled"}}
		archiveAPI(t, s, token, path, bad, 400, nil)
	}
	archiveAPI(t, s, token, "archive/samples", map[string]string{"keyword": strings.Repeat("a", 192<<10)}, 413, nil)
}
