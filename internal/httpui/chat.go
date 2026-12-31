package httpui

import (
	"context"
	"net/http"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

// 会话号与词典查询条件只走请求体。返回正文前重新核对配对和业务读权。
func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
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
	if r.Method == "GET" && r.URL.Path == "/api/chat/sessions" {
		v, err := s.App.ListChats(ctx)
		s.sendReading(w, r, v, err)
		return
	}
	if r.Method != "POST" {
		fail(w, 404, "missing")
		return
	}
	switch r.URL.Path {
	case "/api/chat/new":
		var c app.Decision
		if !s.command(w, r, &c) {
			return
		}
		id, err := s.App.NewChat(ctx, c)
		businessReply(w, 200, id, err)
	case "/api/chat/read", "/api/chat/input":
		var c app.ChatRead
		if !s.command(w, r, &c) {
			return
		}
		allow := s.App.AllowChatRead
		if r.URL.Path == "/api/chat/input" {
			allow = s.App.AllowChatInput
		}
		v, err := allow(ctx, c)
		businessReply(w, 200, v, err)
	case "/api/chat/turns":
		var q struct {
			// Session 只取本次选中的会话。
			Session string `json:"session"`
		}
		if !s.command(w, r, &q) {
			return
		}
		v, err := s.App.ChatTurns(ctx, q.Session)
		s.sendReading(w, r, v, err)
	case "/api/chat/preview":
		var q app.ChatQuery
		if !s.command(w, r, &q) {
			return
		}
		v, err := s.App.PreviewChat(ctx, q)
		s.sendReading(w, r, v, err)
	case "/api/chat/send":
		var c app.ChatSubmission
		if !s.command(w, r, &c) {
			return
		}
		v, err := s.App.SubmitChat(ctx, c)
		businessReply(w, 202, v, err)
	case "/api/chat/cancel":
		var c app.ModelCancellation
		if !s.command(w, r, &c) {
			return
		}
		v, err := s.App.CancelChat(ctx, c)
		businessReply(w, 200, v, err)
	default:
		fail(w, 404, "missing")
	}
}
