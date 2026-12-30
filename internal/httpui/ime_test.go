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
	archiveAPI(t, s, token, "ime/prepare", basis(t, s, token, key), 200, &result)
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

func TestIMERevokeOnDelivery(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	grant := imeTicket(t, s, token, "1")
	revokeOnCheck(t, s, token, grant, 3)
	if w := serve(s, imeRequest(token, grant, imeForm)); w.Code != 403 || strings.Contains(w.Body.String(), "知年") {
		t.Fatal("移交前撤权仍有正文", w.Code)
	}
}
