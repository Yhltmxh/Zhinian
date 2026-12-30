package httpui

import (
	"context"
	"net/http"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

// 接收许可通过单值请求头先核对，不能为了读许可先读出未获准的词表。
func (s *Server) ime(w http.ResponseWriter, r *http.Request) {
	if s.App == nil {
		fail(w, 503, "unavailable")
		return
	}
	end, ok := s.session(r)
	if !ok {
		fail(w, 401, "session_expired")
		return
	}
	ctx, cancel := context.WithDeadline(r.Context(), end)
	defer cancel()
	if r.Method != "POST" {
		fail(w, 404, "missing")
		return
	}
	switch r.URL.Path {
	case "/api/ime/prepare":
		var cmd app.Decision
		if !s.command(w, r, &cmd) {
			return
		}
		receipt, err := s.App.PrepareIME(ctx, cmd)
		businessReply(w, 200, receipt, err)
	case "/api/ime/preview":
		grant := r.Header.Get("X-Zhinian-Upload")
		if !single(r, "X-Zhinian-Upload", grant) || grant == "" {
			fail(w, 400, "invalid")
			return
		}
		if r.ContentLength > app.MaxIMEBytes {
			fail(w, 413, "too_large")
			return
		}
		view, err := s.App.PreviewIME(ctx, grant, uploadBody{Reader: r.Body, transport: http.NewResponseController(w)})
		s.sendReading(w, r, view, err)
	default:
		fail(w, 404, "missing")
	}
}
