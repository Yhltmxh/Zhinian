package httpui

import (
	"encoding/json/v2"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

const exportBody = `[{"id":"s1","title":"模拟导入","mapping":{"a":{"id":"a","message":{"id":"m","author":{"role":"user"},"content":{"content_type":"text","parts":["不交给清单"]}},"parent":null,"children":[]}}}]`

func permission(t *testing.T, s *Server, token string) string {
	t.Helper()
	var receipt struct {
		ID string `json:"id"`
	}
	cmd := app.UploadCommand{Decision: basis(t, s, token, "1"), Collection: 1}
	archiveAPI(t, s, token, "imports/prepare", cmd, 200, &receipt)
	if receipt.ID == "" {
		t.Fatal("未取得接收许可")
	}
	return receipt.ID
}

func uploadRequest(token, id string) *http.Request {
	r := request("POST", "/api/imports/inspect", exportBody, token)
	r.Header.Set("Content-Type", "application/octet-stream")
	r.Header.Set("X-Zhinian-Upload", id)
	r.Header.Set("X-Zhinian-Collection", "1")
	return r
}

func TestRevokeBeforePreviewDelivery(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	defer s.App.Stop()
	grant := permission(t, s, token)
	revokeOnCheck(t, s, token, grant, 2)
	if w := serve(s, uploadRequest(token, grant)); w.Code != 410 || w.Body.String() != `{"error":"expired"}` {
		t.Fatal("上传结束后撤权仍交付清单", w.Code)
	}
}

func TestUploadAPI(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	s, token := taskServer(t, t.TempDir())
	defer s.App.Stop()
	grant := permission(t, s, token)
	w := serve(s, uploadRequest(token, grant))
	var p app.Preview
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &p) != nil || p.Collection != 1 || p.ID != grant || len(p.Options) != 1 || p.Options[0].Bytes == 0 || strings.Contains(w.Body.String(), "不交给清单") {
		t.Fatal("清单错误", w.Code)
	}
	if res := serve(s, uploadRequest(token, grant)); res.Code != 403 {
		t.Fatal("重复上传未被拒绝", res.Code)
	}
	ticket := app.UploadTicket{Grant: grant, Collection: 1}
	if raw := archiveAPI(t, s, token, "imports/preview", ticket, 200, nil); raw != w.Body.String() {
		t.Fatal("原清单丢失")
	}
	save := app.ImportCommand{Decision: basis(t, s, token, "2"), PreviewID: p.ID, Selected: []string{p.Options[0].ID}}
	archiveAPI(t, s, token, "imports", save, 202, nil)
	archiveAPI(t, s, token, "imports/preview", ticket, 410, nil)
}

func TestUploadBoundary(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	defer s.App.Stop()
	head := basis(t, s, token, "1")
	archiveAPI(t, s, token, "imports/prepare", map[string]any{"requestKey": head.RequestKey, "expectedIdentity": head.ExpectedIdentity, "collection": 1}, 400, nil)
	archiveAPI(t, s, token, "imports/prepare", map[string]any{"requestKey": head.RequestKey, "expectedIdentity": head.ExpectedIdentity, "expectedRevision": 0, "collection": 1, "path": "private"}, 400, nil)
	id := permission(t, s, token)
	for _, tc := range []struct {
		code  int
		alter func(*http.Request)
	}{
		{401, func(r *http.Request) { r.Header.Del("X-Zhinian-Session") }},
		{403, func(r *http.Request) { r.Header.Set("Origin", "https://outside.invalid") }},
		{403, func(r *http.Request) { r.URL.Path = "/api/imports" }},
		{403, func(r *http.Request) { r.Header.Set("Content-Type", "application/json") }},
		{403, func(r *http.Request) { r.Header.Set("Content-Encoding", "gzip") }},
		{400, func(r *http.Request) { r.Header.Add("X-Zhinian-Upload", id) }},
		{400, func(r *http.Request) { r.Header.Set("X-Zhinian-Collection", "01") }},
		{400, func(r *http.Request) { r.Header.Del("X-Zhinian-Collection") }},
		{403, func(r *http.Request) { r.Header.Set("X-Zhinian-Collection", "2") }},
		{413, func(r *http.Request) { r.ContentLength = 33 << 20 }},
	} {
		r := uploadRequest(token, id)
		body := strings.NewReader(exportBody)
		r.Body = io.NopCloser(body)
		tc.alter(r)
		if w := serve(s, r); w.Code != tc.code || body.Len() != len(exportBody) {
			t.Fatalf("不当读取或拒绝码错误 %d/%d", w.Code, tc.code)
		}
	}
	r := uploadRequest(token, id)
	r.Body = io.NopCloser(strings.NewReader("private-filename"))
	r.ContentLength = -1
	if w := serve(s, r); w.Code != 422 || strings.Contains(w.Body.String(), "private-filename") {
		t.Fatal("解析失败时响应异常", w.Code)
	}
}

type expiryReader struct {
	source io.Reader
	expire func()
}

// Read 在第一次传输期间模拟配对失效，结果交付时必须再核实。
func (r expiryReader) Read(p []byte) (int, error) { r.expire(); return r.source.Read(p) }

func TestUploadSessionExpires(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	defer s.App.Stop()
	r := uploadRequest(token, permission(t, s, token))
	r.Body = io.NopCloser(expiryReader{source: r.Body, expire: func() { s.now = func() time.Time { return time.Now().Add(time.Hour) } }})
	if w := serve(s, r); w.Code != 401 || strings.Contains(w.Body.String(), "模拟导入") {
		t.Fatal("过期会话收到预检标题", w.Code)
	}
}
