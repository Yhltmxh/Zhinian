package httpui

import (
	"context"
	"net/http"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

// models 只收发非敏感配置。等待并发保存时会话可能过期，返回账号别名前再核对。
func (s *Server) models(w http.ResponseWriter, r *http.Request) {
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
	var v any
	var err error
	credentials := r.URL.Path == "/api/settings/credentials"
	switch {
	case credentials && r.Method == http.MethodPost:
		var cmd app.KeyChange
		if !s.command(w, r, &cmd) {
			return
		}
		if cmd.Action == "protect" || cmd.Action == "memory" {
			// 等待 Windows 窗口时不能沿用普通 HTTP 的三十秒写期限。
			// 只延长这一条已配对请求，预留五秒返回结果，不延长配对。
			limit := time.Now().Add(2*time.Minute + 5*time.Second)
			if limit.After(end) {
				limit = end
			}
			work, stop := context.WithDeadline(ctx, limit.Add(-5*time.Second))
			defer stop()
			if err := http.NewResponseController(w).SetWriteDeadline(limit); err != nil {
				fail(w, 503, "unavailable")
				return
			}
			ctx = work
		}
		v, err = s.App.ChangeModelKey(ctx, cmd)
	case credentials:
		v, err = s.App.ModelAccess(ctx)
	case r.Method == http.MethodPost:
		var cmd app.ModelChange
		if !s.command(w, r, &cmd) {
			return
		}
		v, err = s.App.SetModelSettings(ctx, cmd)
	default:
		v, err = s.App.ModelSettings(ctx)
	}
	if !s.authenticated(r) {
		fail(w, 401, "session_expired")
		return
	}
	businessReply(w, 200, v, err)
}
