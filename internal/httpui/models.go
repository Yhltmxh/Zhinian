package httpui

import (
	"context"
	"net/http"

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
