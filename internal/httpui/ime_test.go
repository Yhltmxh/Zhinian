package httpui

import (
	"encoding/json/v2"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

const imeForm = `{"rows":[{"id":"11111111111111111111111111111111","kind":"word","text":"知年","code":"zhi nian","selected":true}]}`

func imeTicket(t *testing.T, s *Server, token, key string) string {
	t.Helper()
	var result struct {
		ID string `json:"id"`
	}
	archiveAPI(t, s, token, "ime/prepare", app.IMEPrepare{Decision: basis(t, s, token, key)}, 200, &result)
	if result.ID == "" {
		t.Fatal("缺接收编号")
	}
	return result.ID
}

func imeRequest(token, grant, body string) *http.Request {
	r := request("POST", "/api/ime/preview", body, token)
	r.Header.Set("X-Zhinian-Upload", grant)
	return r
}

func TestIMEPaired(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	grant := imeTicket(t, s, token, "1")
	for _, tc := range []struct {
		status int
		change func(r *http.Request)
	}{
		{401, func(r *http.Request) { r.Header.Del("X-Zhinian-Session") }},
		{403, func(r *http.Request) { r.Header.Set("Origin", "http://localhost") }},
		{403, func(r *http.Request) { r.Host = "localhost" }},
		{403, func(r *http.Request) { r.Header.Del("X-Zhinian-Request") }},
		{403, func(r *http.Request) { r.Header.Set("Content-Encoding", "gzip") }},
		{400, func(r *http.Request) { r.Header.Add("X-Zhinian-Upload", grant) }},
		{413, func(r *http.Request) { r.ContentLength = app.MaxIMEBytes + 1 }},
	} {
		r := imeRequest(token, grant, imeForm)
		tc.change(r)
		w := serve(s, r)
		if w.Code != tc.status || strings.Contains(w.Body.String(), "知年") || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Connection") != "close" {
			t.Errorf("接收前拒绝不完整 %d，预期 %d", w.Code, tc.status)
		}
	}
	w := serve(s, imeRequest(token, grant, imeForm))
	var p app.IMEPreview
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil || p.Words != 1 || p.Grant != grant || !strings.HasSuffix(p.Dictionary, "知年\tzhi nian\t100\n") {
		t.Fatal("未交付本次预览", w.Code)
	}
	if w := serve(s, imeRequest(token, grant, imeForm)); w.Code != 403 || strings.Contains(w.Body.String(), "知年") {
		t.Fatal("接收许可可重放")
	}
	grant = imeTicket(t, s, token, "2")
	w = serve(s, imeRequest(token, grant, strings.Replace(imeForm, "zhi nian", "", 1)))
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil || len(p.Errors) != 1 || p.Errors[0].Line != 1 || p.Errors[0].Field != "code" || strings.Contains(w.Body.String(), "知年") {
		t.Fatal("错误未定位或泄露原文")
	}
	grant = imeTicket(t, s, token, "3")
	if w := serve(s, imeRequest(token, grant, strings.Replace(imeForm, "true", `true,"path":"secret"`, 1))); w.Code != 400 || strings.Contains(w.Body.String(), "secret") {
		t.Fatal("接受额外字段或错误回显")
	}
	grant = imeTicket(t, s, token, "4")
	s.now = func() time.Time { return time.Now().Add(time.Hour) }
	if w := serve(s, imeRequest(token, grant, imeForm)); w.Code != 401 || strings.Contains(w.Body.String(), "知年") {
		t.Fatal("过期会话仍能接收")
	}
}

func TestIMEPhrases(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	body := strings.TrimSuffix(imeForm, "]}") + `,{"id":"22222222222222222222222222222222","kind":"phrase","text":"<img src=https://example.invalid/>","code":"pic","selected":true}]}`
	for i, key := range []string{"1", "2"} {
		if i == 1 {
			body = strings.Replace(body, "<img", `\n#@/db_name<img`, 1)
		}
		grant := imeTicket(t, s, token, key)
		w := serve(s, imeRequest(token, grant, body))
		var p app.IMEPreview
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil || w.Header().Get("Content-Type") != "application/json" {
			t.Fatal("词表未以 JSON 交付", w.Code, w.Header().Get("Content-Type"))
		}
		if i == 0 && (p.Words != 1 || p.Phrases != 1 || strings.Contains(p.Dictionary, "<img") || !strings.Contains(p.Table, "<img src=https://example.invalid/>\tpic\t1\n")) {
			t.Fatal("未保留纯文本或词表混用")
		}
		if i == 1 && (len(p.Errors) != 1 || p.Errors[0].Line != 2 || strings.Contains(w.Body.String(), "example.invalid") || p.Dictionary != "" || p.Table != "") {
			t.Fatal("换行注入未阻止或回显正文")
		}
	}
}

func TestIMEVersions(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	var h app.IMEHistory
	archiveAPI(t, s, "", "ime/history", nil, 401, nil)
	archiveAPI(t, s, token, "ime/history", nil, 200, &h)
	if h.Revision != 0 {
		t.Fatal("初次启动已有词表")
	}
	archiveAPI(t, s, token, "ime/prepare", basis(t, s, token, "1"), 400, nil)
	grant := imeTicket(t, s, token, "1")
	w := serve(s, imeRequest(token, grant, imeForm))
	var p app.IMEPreview
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil || p.Version != 1 {
		t.Fatal("没有预期的版本号")
	}
	c := app.IMESave{Decision: basis(t, s, token, "2"), Grant: grant}
	data := map[string]any{"grant": grant, "expectedRevision": c.ExpectedRevision, "expectedIdentity": c.ExpectedIdentity, "requestKey": c.RequestKey}
	archiveAPI(t, s, token, "ime/save", data, 400, nil)
	data["keep"] = false
	data["rows"] = "个人合成内容"
	archiveAPI(t, s, token, "ime/save", data, 400, nil)
	delete(data, "rows")
	delete(data, "expectedRevision")
	archiveAPI(t, s, token, "ime/save", data, 400, nil)
	var saved app.IMESaved
	first := archiveAPI(t, s, token, "ime/save", c, 200, &saved)
	if saved.Version != 1 || saved.Grant == "" || strings.Contains(first, "知年") || archiveAPI(t, s, token, "ime/save", c, 200, nil) != first {
		t.Fatal("回执重交异常或附带正文")
	}
	c.Keep = true
	archiveAPI(t, s, token, "ime/save", c, 409, nil)
	raw := archiveAPI(t, s, token, "ime/history", nil, 200, &h)
	if strings.Contains(raw, "知年") || strings.Contains(raw, c.RequestKey) || h.Revision != 1 || len(h.Versions) != 1 || h.Versions[0].Read != "" {
		t.Fatal("历史清单泄密或已可读")
	}
	archiveAPI(t, s, token, "ime/open", app.IMERef{Version: 1, Read: saved.Grant}, 403, nil)
	var auth struct {
		ID string `json:"id"`
	}
	archiveAPI(t, s, token, "ime/read", app.IMERead{Decision: basis(t, s, token, "3"), Version: 1}, 200, &auth)
	var opened app.IMEOpened
	q := app.IMERef{Version: 1, Read: auth.ID}
	archiveAPI(t, s, token, "ime/open", q, 200, &opened)
	if opened.Read != auth.ID || len(opened.Rows) != 1 || opened.Rows[0].Text != "知年" {
		t.Fatal("整版读回不完整")
	}
	archiveAPI(t, s, token, "ime/prepare", app.IMEPrepare{Decision: basis(t, s, token, "4")}, 409, nil)
	revokeOnCheck(t, s, token, auth.ID, 4)
	if raw := archiveAPI(t, s, token, "ime/open", q, 403, nil); strings.Contains(raw, "知年") {
		t.Fatal("交付前撤权后仍有内容")
	}
}

func TestIMERevokeOnDelivery(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	grant := imeTicket(t, s, token, "1")
	revokeOnCheck(t, s, token, grant, 3)
	if w := serve(s, imeRequest(token, grant, imeForm)); w.Code != 403 || strings.Contains(w.Body.String(), "知年") {
		t.Fatal("移交前撤权仍有正文", w.Code)
	}
}

func imeSaveRead(t *testing.T, s *Server, token string, base app.IMERef, keys, form string) app.IMERef {
	t.Helper()
	var r struct {
		ID string `json:"id"`
	}
	archiveAPI(t, s, token, "ime/prepare", app.IMEPrepare{Decision: basis(t, s, token, keys[:1]), Base: base.Version, Read: base.Read}, 200, &r)
	if w := serve(s, imeRequest(token, r.ID, form)); w.Code != 200 {
		t.Fatal("无法接收词表", w.Code)
	}
	archiveAPI(t, s, token, "ime/save", app.IMESave{Decision: basis(t, s, token, keys[1:2]), Grant: r.ID}, 200, nil)
	version := base.Version + 1
	archiveAPI(t, s, token, "ime/read", app.IMERead{Decision: basis(t, s, token, keys[2:]), Version: version}, 200, &r)
	return app.IMERef{Version: version, Read: r.ID}
}

func TestIMECompare(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	first := imeSaveRead(t, s, token, app.IMERef{}, "123", imeForm)
	second := imeSaveRead(t, s, token, first, "456", `{"rows":[]}`)
	q := app.IMECompare{From: first, To: second, Revision: 2}
	var v app.IMEComparison
	archiveAPI(t, s, "", "ime/compare", q, 401, nil)
	archiveAPI(t, s, token, "ime/compare", map[string]any{"from": first, "to": second}, 400, nil)
	archiveAPI(t, s, token, "ime/compare", q, 200, &v)
	if v.IMECompare != q || len(v.Changes.Removed) != 1 || v.Changes.Removed[0].Text != "知年" {
		t.Fatal("旧版选用项未列为移除")
	}
	revokeOnCheck(t, s, token, first.Read, 4)
	if raw := archiveAPI(t, s, token, "ime/compare", q, 403, nil); strings.Contains(raw, "知年") {
		t.Fatal("交付前起点撤权，仍返回差异")
	}
}

func TestIMERebuild(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	one := imeSaveRead(t, s, token, app.IMERef{}, "123", imeForm)
	two := imeSaveRead(t, s, token, one, "456", `{"rows":[]}`)
	archiveAPI(t, s, token, "permissions/revoke", app.RevokeCommand{Decision: basis(t, s, token, "7"), Grant: two.Read}, 200, nil)
	cmd := app.IMEPrepare{Decision: basis(t, s, token, "8"), Base: 2, Read: one.Read}
	archiveAPI(t, s, token, "ime/prepare", cmd, 403, nil)
	for _, pair := range []map[string]any{
		{"rebuildEmpty": true, "rebuildFrom": 0},
		{"rebuildEmpty": false, "rebuildFrom": 1, "read": one.Read},
		{"rebuildFrom": 0, "read": one.Read},
		{"rebuildEmpty": false},
	} {
		pair["expectedRevision"] = cmd.ExpectedRevision
		pair["expectedIdentity"] = cmd.ExpectedIdentity
		pair["requestKey"] = cmd.RequestKey
		pair["base"] = 2
		archiveAPI(t, s, token, "ime/prepare", pair, 400, nil)
	}
	cmd.RebuildFrom = 1
	cmd.RebuildEmpty = true
	archiveAPI(t, s, token, "ime/prepare", cmd, 400, nil)
	cmd.RebuildEmpty = false
	var r struct {
		ID string `json:"id"`
	}
	archiveAPI(t, s, token, "ime/prepare", cmd, 200, &r)
	if w := serve(s, imeRequest(token, r.ID, imeForm)); w.Code != 200 {
		t.Fatal("未接收重建")
	}
	save := app.IMESave{Decision: basis(t, s, token, "9"), Grant: r.ID}
	archiveAPI(t, s, token, "ime/save", save, 400, nil)
	save.Rebuild = true
	archiveAPI(t, s, token, "ime/save", save, 200, nil)
	var h app.IMEHistory
	archiveAPI(t, s, token, "ime/history", nil, 200, &h)
	if h.Revision != 3 || !h.Versions[0].Rebuilt || h.Versions[1].Read != "" {
		t.Fatal("重建未按原修订推进")
	}
}
