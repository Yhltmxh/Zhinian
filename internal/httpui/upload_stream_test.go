package httpui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

type observedBody struct {
	// ReadCloser 仍使用本机连接的原始正文。
	io.ReadCloser
	once    sync.Once
	started chan struct{}
}

// Read 确认业务已经开始接收，避免把“撤销时尚未开始”当成中断成功。
func (b *observedBody) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.started) })
	return b.ReadCloser.Read(p)
}

func TestRevokeInterruptsHTTPUpload(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	defer s.App.Stop()
	id := permission(t, s, token)
	started, done := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		r.Body = &observedBody{ReadCloser: r.Body, started: started}
		s.ServeHTTP(w, r)
	}))
	defer server.Close()
	source, writer := io.Pipe()
	defer writer.Close()
	req, err := http.NewRequestWithContext(t.Context(), "POST", server.URL+"/api/imports/inspect", source)
	if err != nil {
		t.Fatal("无法构造合成上传")
	}
	req.Host = host
	req.Header = uploadRequest(token, id).Header.Clone()
	result := make(chan int, 1)
	go func() {
		res, err := server.Client().Do(req)
		if err != nil {
			result <- 0
			return
		}
		defer res.Body.Close()
		result <- res.StatusCode
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("停顿输入未进入已批准的读取")
	}
	archiveAPI(t, s, token, "permissions/revoke", app.RevokeCommand{Decision: basis(t, s, token, "2"), Grant: id}, 200, nil)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("必须靠客户端关闭才能解除已撤销输入的阻塞")
	}
	// 接收时被中断可能让客户端直接断连，绝不能收到清单或自动重发。
	if err := writer.Close(); err != nil {
		t.Fatal("关闭测试上传失败")
	}
	select {
	case status := <-result:
		if status >= 200 && status < 300 {
			t.Fatal("撤销后仍返回成功")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("客户端未退出")
	}
	archiveAPI(t, s, token, "imports/preview", app.UploadTicket{Grant: id, Collection: 1}, 410, nil)
}
