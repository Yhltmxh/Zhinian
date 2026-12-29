package httpui

import (
	"net/http"
	"strings"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

// archive 只转交签收选择、命令与清单编号，拒绝由界面提供的文件路径或替换正文。
func (s *Server) archive(w http.ResponseWriter, r *http.Request) {
	if s.App == nil {
		fail(w, 503, "unavailable")
		return
	}
	ctx := r.Context()
	path := r.URL.Path
	if r.Method == "GET" {
		var result any
		var err error
		switch {
		case path == "/api/permissions":
			result, err = s.App.Permissions()
		case path == "/api/archive":
			result, err = s.App.Archives(ctx)
		case strings.HasPrefix(path, "/api/archive/"):
			result, err = s.App.Original(ctx, strings.TrimPrefix(path, "/api/archive/"))
		default:
			fail(w, 404, "missing")
			return
		}
		// 从磁盘重建清单可能跨过当前页面的配对期限。
		if !s.authenticated(r) {
			fail(w, 401, "session_expired")
			return
		}
		businessReply(w, 200, result, err)
		return
	}
	switch path {
	case "/api/imports/examples":
		var cmd app.Decision
		if !s.command(w, r, &cmd) {
			return
		}
		p, err := s.App.PreviewExamples(ctx, cmd)
		businessReply(w, 200, p, err)
	case "/api/imports":
		var cmd app.ImportCommand
		if !s.command(w, r, &cmd) {
			return
		}
		j, err := s.App.SubmitImport(ctx, cmd)
		businessReply(w, 202, j, err)
	case "/api/permissions/read":
		var cmd app.ReadCommand
		if !s.command(w, r, &cmd) {
			return
		}
		receipt, err := s.App.AllowRead(ctx, cmd)
		businessReply(w, 200, receipt, err)
	case "/api/permissions/revoke":
		var cmd app.RevokeCommand
		if !s.command(w, r, &cmd) {
			return
		}
		receipt, err := s.App.Revoke(ctx, cmd)
		businessReply(w, 200, receipt, err)
	default:
		fail(w, 404, "missing")
	}
}
