package httpui

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/local"
)

// 用真实配对和独立合成目标。暂不启动后台循环，便于在排队期间通过 HTTP 取消。
func imeExportServer(t *testing.T) (*Server, string, string) {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := t.TempDir()
	d, err := local.OpenWorkspaceWithIME(t.TempDir(), "", "", "", root)
	if err != nil {
		t.Fatal(err)
	}
	var code string
	s := New(host, func(value string) error { code = value; return nil })
	s.App = app.New(d)
	t.Cleanup(func() {
		s.App.Stop()
		if err := d.Close(); err != nil {
			t.Error(err)
		}
	})
	if err = s.PairingCode(); err != nil {
		t.Fatal(err)
	}
	return s, paired(t, s, code), root
}

func TestIMEExportHTTP(t *testing.T) {
	s, token, root := imeExportServer(t)
	ref := imeSaveRead(t, s, token, app.IMERef{}, "123", imeForm)
	const path = "ime/exports"
	for _, url := range []string{path, path + "/preview", path + "/cancel"} {
		archiveAPI(t, s, "", url, nil, 401, nil)
		archiveAPI(t, s, "", url, struct{}{}, 401, nil)
		archiveAPI(t, s, token, url, struct{}{}, 400, nil)
	}
	var p app.IMEExports
	raw := archiveAPI(t, s, token, path+"/list", struct{}{}, 200, &p)
	if p.Target.ID == "" || p.Target.Name != filepath.Base(root) || p.Blocked != "" || p.Revision != 1 || containsExportPath(raw, filepath.Dir(root)) {
		t.Fatal("目标信息错误")
	}
	query := app.IMEExportQuery{Decision: basis(t, s, token, "4"), Revision: 1, Output: ref, Target: p.Target.ID, Mode: "unknown"}
	var v app.IMEExportPreview
	archiveAPI(t, s, token, path+"/preview", query, 200, &v)
	if v.Query != query || v.LastVersion != 0 || v.Changes != nil || v.Ticket == "" || v.ID == "" || v.Words != 1 || !strings.Contains(v.Dictionary, "知年") {
		t.Fatal("导出预览不完整")
	}
	c := app.IMEExportCommand{IMEExportQuery: query, Ticket: v.Ticket}
	fields := func(in any) map[string]any {
		t.Helper()
		b, err := json.Marshal(in)
		var m map[string]any
		if err != nil || json.Unmarshal(b, &m) != nil {
			t.Fatal("无法构造命令")
		}
		return m
	}
	for _, field := range []string{"last", "baseline", "expectedRevision", "mode", "revision", "output", "target", "requestKey", "expectedIdentity", "ticket", "keep"} {
		m := fields(c)
		delete(m, field)
		archiveAPI(t, s, token, path, m, 400, nil)
		m[field] = nil
		archiveAPI(t, s, token, path, m, 400, nil)
		if field != "ticket" && field != "keep" {
			m = fields(query)
			delete(m, field)
			archiveAPI(t, s, token, path+"/preview", m, 400, nil)
		}
	}
	for _, field := range []string{"path", "dir", "table", "dictionary", "id", "rows", "filename"} {
		m := fields(c)
		m[field] = "不得回显"
		if raw := archiveAPI(t, s, token, path, m, 400, nil); strings.Contains(raw, "不得回显") {
			t.Fatal("拒绝输入出现在错误响应")
		}
	}
	bad := c
	bad.Target = strings.Repeat("8", 64)
	if b := archiveAPI(t, s, token, path, bad, 409, nil); b != `{"error":"ime_target"}` {
		t.Fatal("未明确提示目标失效")
	}
	archiveAPI(t, s, token, path, c, 409, nil)
	archiveAPI(t, s, token, path+"/preview", query, 200, &v)
	c.Ticket = v.Ticket
	var j app.IMEExportJob
	accepted := archiveAPI(t, s, token, path, c, 202, &j)
	if j.ID != v.ID || j.Version != ref.Version || j.State != "queued" || j.Grant == "" || archiveAPI(t, s, token, path, c, 202, nil) != accepted {
		t.Fatal("签收或按原命令查询不符")
	}
	changed := c
	changed.Mode = "first"
	archiveAPI(t, s, token, path, changed, 409, nil)
	raw = archiveAPI(t, s, token, path+"/list", struct{}{}, 200, &p)
	if len(p.Jobs) != 1 || p.Jobs[0] != j || p.Blocked != "pending" {
		t.Fatal("无法重连查询")
	}
	for _, secret := range []string{"知年", v.Ticket, query.RequestKey, ref.Read, "zhinian.dict.yaml"} {
		if strings.Contains(raw+accepted, secret) || containsExportPath(raw+accepted, filepath.Dir(root)) {
			t.Fatal("签收和任务清单携带多余字段")
		}
	}
	wrong := app.IMEExportCancel{ID: j.ID, Grant: ref.Read}
	archiveAPI(t, s, token, path+"/cancel", wrong, 409, nil)
	cancel := app.IMEExportCancel{ID: j.ID, Grant: j.Grant}
	var stopped app.IMEExportJob
	reply := archiveAPI(t, s, token, path+"/cancel", cancel, 200, &stopped)
	if stopped.State != "cancelled" || stopped.Grant != "" || archiveAPI(t, s, token, path+"/cancel", cancel, 200, nil) != reply {
		t.Fatal("取消未落稳")
	}
	if list, err := os.ReadDir(root); err != nil || len(list) != 0 {
		t.Fatal("预览或排队取消仍写文件", err)
	}
}

func TestIMEExportHTTPNoDirectory(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	ref := imeSaveRead(t, s, token, app.IMERef{}, "123", imeForm)
	var p app.IMEExports
	archiveAPI(t, s, token, "ime/exports/list", struct{}{}, 200, &p)
	if p.Blocked != "unavailable" || p.Target.ID != "" || len(p.Jobs) != 0 {
		t.Fatal("没有独立目标却允许导出")
	}
	q := app.IMEExportQuery{Decision: basis(t, s, token, "4"), Revision: 1, Output: ref, Target: strings.Repeat("b", 64), Mode: "first"}
	if raw := archiveAPI(t, s, token, "ime/exports/preview", q, 409, nil); raw != `{"error":"ime_target"}` {
		t.Fatal("未提示用户核对目标")
	}
}

func TestIMEExportHTTPRevokeOnDelivery(t *testing.T) {
	s, token, _ := imeExportServer(t)
	ref := imeSaveRead(t, s, token, app.IMERef{}, "123", imeForm)
	var p app.IMEExports
	archiveAPI(t, s, token, "ime/exports/list", struct{}{}, 200, &p)
	query := app.IMEExportQuery{Decision: basis(t, s, token, "4"), Revision: 1, Output: ref, Target: p.Target.ID, Mode: "first"}
	// 外层会话、词表入口、命令解码均成功，在预览编码完成后撤回读权。
	revokeOnCheck(t, s, token, ref.Read, 4)
	if raw := archiveAPI(t, s, token, "ime/exports/preview", query, 409, nil); raw != `{"error":"conflict"}` {
		t.Fatal("交付前撤权后仍有正文或确认号")
	}
}

func TestIMEExportHTTPPreviousTarget(t *testing.T) {
	s, token, _ := imeExportServer(t)
	ref := imeSaveRead(t, s, token, app.IMERef{}, "123", imeForm)
	var p app.IMEExports
	archiveAPI(t, s, token, "ime/exports/list", struct{}{}, 200, &p)
	query := app.IMEExportQuery{Decision: basis(t, s, token, "4"), Revision: 1, Output: ref, Target: p.Target.ID, Mode: "first"}
	var v app.IMEExportPreview
	archiveAPI(t, s, token, "ime/exports/preview", query, 200, &v)
	var j app.IMEExportJob
	archiveAPI(t, s, token, "ime/exports", app.IMEExportCommand{IMEExportQuery: query, Ticket: v.Ticket}, 202, &j)
	archiveAPI(t, s, token, "ime/exports/cancel", app.IMEExportCancel{ID: j.ID, Grant: j.Grant}, 200, nil)
	// 即使取消后目录为空，曾经签收过的目标也不能用于重建后首次发布。
	var r struct {
		ID string `json:"id"`
	}
	archiveAPI(t, s, token, "ime/prepare", app.IMEPrepare{Decision: basis(t, s, token, "5"), Base: 1, RebuildEmpty: true}, 200, &r)
	if w := serve(s, imeRequest(token, r.ID, imeForm)); w.Code != 200 {
		t.Fatal("未接收新词库")
	}
	archiveAPI(t, s, token, "ime/save", app.IMESave{Decision: basis(t, s, token, "6"), Grant: r.ID, Rebuild: true}, 200, nil)
	archiveAPI(t, s, token, "ime/read", app.IMERead{Decision: basis(t, s, token, "7"), Version: 2}, 200, &r)
	query.Output = app.IMERef{Version: 2, Read: r.ID}
	query.Decision = basis(t, s, token, "8")
	query.Revision = 2
	if raw := archiveAPI(t, s, token, "ime/exports/preview", query, 409, nil); raw != `{"error":"ime_fresh"}` {
		t.Fatal("未提示另选目录")
	}
}

func TestIMEExportListOrigin(t *testing.T) {
	s, token, root := imeExportServer(t)
	ref := imeSaveRead(t, s, token, app.IMERef{}, "123", imeForm)
	p, err := s.App.ListIMEExports(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	q := app.IMEExportQuery{Decision: basis(t, s, token, "4"), Revision: 1, Output: ref, Target: p.Target.ID, Mode: "first"}
	v, err := s.App.PreviewIMEExport(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	j, err := s.App.SubmitIMEExport(t.Context(), app.IMEExportCommand{IMEExportQuery: q, Ticket: v.Ticket})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.App.Run(t.Context()) }()
	defer func() {
		s.App.Stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	end := time.Now().Add(10 * time.Second)
	for time.Now().Before(end) {
		p, err = s.App.ListIMEExports(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if p.Latest == j.ID {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if p.Latest != j.ID {
		t.Fatal("未能发布合成成品")
	}
	file := filepath.Join(root, j.ID, "zhinian_phrase.txt")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, []byte("人工"), 0600); err != nil {
		t.Fatal(err)
	}
	// 核查可能补记暂停。缺同源证明或只做普通 GET 均不能触发。
	for _, key := range []string{"Origin", "Content-Type", "X-Zhinian-Request"} {
		r := request("POST", "/api/ime/exports/list", "{}", token)
		r.Header.Del(key)
		if w := serve(s, r); w.Code != 403 {
			t.Fatal("缺失同源要求仍可核查")
		}
	}
	archiveAPI(t, s, token, "ime/exports", nil, 404, nil)
	archiveAPI(t, s, token, "ime/exports/list", nil, 404, nil)
	archiveAPI(t, s, "", "ime/exports/list", struct{}{}, 401, nil)
	archiveAPI(t, s, token, "ime/exports/list", map[string]string{"path": "非法"}, 400, nil)
	if err = os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	archiveAPI(t, s, token, "ime/exports/list", struct{}{}, 200, &p)
	if p.Latest != j.ID || p.Blocked != "" {
		t.Fatal("被拒绝的请求改动了状态")
	}
	if err = os.WriteFile(file, []byte("人工"), 0600); err != nil {
		t.Fatal(err)
	}
	archiveAPI(t, s, token, "ime/exports/list", struct{}{}, 200, &p)
	if p.Blocked != "changed" || p.Jobs[0].State != "review" {
		t.Fatal("未按权核实外改")
	}
}

func containsExportPath(encoded, dir string) bool {
	raw, err := json.Marshal(dir)
	return err != nil || strings.Contains(encoded, string(raw[1:len(raw)-1]))
}

func TestIMEExportHTTPPathCheck(t *testing.T) {
	encoded, err := json.Marshal(map[string]string{"extra": `C:\合成\专用\目录`})
	if err != nil || !containsExportPath(string(encoded), `C:\合成\专用`) {
		t.Fatal("未识别 JSON 中的路径")
	}
}
