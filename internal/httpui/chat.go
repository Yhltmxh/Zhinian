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
	if r.Method == "GET" && r.URL.Path == "/api/chat/jobs" {
		v, err := s.App.ListChatJobs(ctx)
		s.sendReading(w, r, v, err)
		return
	}
	if r.Method == "GET" && (r.URL.Path == "/api/chat/sessions" || r.URL.Path == "/api/chat/history") {
		list := s.App.ListChats
		if r.URL.Path == "/api/chat/history" {
			list = s.App.ChatHistory
		}
		v, err := list(ctx)
		s.sendReading(w, r, v, err)
		return
	}
	if r.Method != "POST" {
		fail(w, 404, "missing")
		return
	}
	switch r.URL.Path {
	case "/api/chat/new":
		var c app.ChatStart
		if !s.command(w, r, &c) {
			return
		}
		id, err := s.App.StartChat(ctx, c)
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
	case "/api/chat/progress":
		var q struct {
			// Session 和 Job 仅定位原会话的在途问答，不能触发发送。
			Session string `json:"session"`
			// Job 为页面已核对的签收号。
			Job string `json:"job"`
		}
		if !s.command(w, r, &q) {
			return
		}
		v, err := s.App.ChatProgress(ctx, q.Session, q.Job)
		s.sendReading(w, r, v, err)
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
	case "/api/chat/local", "/api/chat/edit-input":
		var c app.DictionaryAccess
		if !s.command(w, r, &c) {
			return
		}
		allow := s.App.AllowDictionaryInput
		if r.URL.Path == "/api/chat/edit-input" {
			allow = s.App.AllowEditInput
		}
		id, err := allow(ctx, c)
		businessReply(w, 200, id, err)
	case "/api/chat/review":
		var c app.DictionaryReview
		if !s.command(w, r, &c) {
			return
		}
		v, err := s.App.ReviewDictionary(ctx, c)
		businessReply(w, 200, v, err)
	case "/api/chat/change":
		session, grant, ok := chatBody(r)
		if !ok {
			fail(w, 400, "invalid")
			return
		}
		parsed := true
		v, err := s.App.ReceiveDictionaryEdit(ctx, session, grant, func() (app.EditCommand, error) {
			var c app.EditCommand
			parsed = s.command(w, r, &c)
			if !parsed {
				return c, app.ErrInvalid
			}
			return c, nil
		})
		if parsed {
			businessReply(w, 200, v, err)
		}
	case "/api/chat/edits":
		var q struct {
			// Session 只列出用户指明的会话。
			Session string `json:"session"`
		}
		if !s.command(w, r, &q) {
			return
		}
		v, err := s.App.ListDictionaryEdits(ctx, q.Session)
		s.sendReading(w, r, v, err)
	case "/api/chat/edit":
		var q app.EditRef
		if !s.command(w, r, &q) {
			return
		}
		v, err := s.App.OpenDictionaryEdit(ctx, q)
		s.sendReading(w, r, v, err)
	case "/api/chat/maintenance":
		var c app.MaintenanceDecision
		if !s.command(w, r, &c) {
			return
		}
		v, err := s.App.FinishMaintenance(ctx, c)
		businessReply(w, 200, v, err)
	case "/api/chat/prepare":
		var c app.EditPrepare
		if !s.command(w, r, &c) {
			return
		}
		v, err := s.App.PrepareDictionaryEdit(ctx, c)
		businessReply(w, 200, v, err)
	case "/api/chat/dictionary":
		session, grant, ok := chatBody(r)
		if !ok {
			fail(w, 400, "invalid")
			return
		}
		parsed := true
		v, err := s.App.ReceiveDictionary(ctx, session, grant, func() (app.DictionaryQuestion, error) {
			var q app.DictionaryQuestion
			parsed = s.command(w, r, &q)
			if !parsed {
				return q, app.ErrInvalid
			}
			return q, nil
		})
		if parsed {
			s.sendReading(w, r, v, err)
		}
	case "/api/chat/recheck":
		var q struct {
			// Session 只核对当前对话。
			Session string `json:"session"`
			// Check 不含原始查询或词典正文。
			Check string `json:"check"`
		}
		if !s.command(w, r, &q) {
			return
		}
		v, err := s.App.ReadDictionary(ctx, q.Session, q.Check)
		s.sendReading(w, r, v, err)
	case "/api/chat/preview":
		session, grant, ok := chatBody(r)
		if !ok {
			fail(w, 400, "invalid")
			return
		}
		parsed := true
		v, err := s.App.ReceiveChatPreview(ctx, session, grant, func() (app.ChatQuery, error) {
			var q app.ChatQuery
			parsed = s.command(w, r, &q)
			if !parsed {
				return q, app.ErrInvalid
			}
			return q, nil
		})
		if parsed {
			s.sendReading(w, r, v, err)
		}
	case "/api/chat/send":
		session, grant, ok := chatBody(r)
		seal := r.Header.Get("X-Zhinian-Preview")
		if !ok || seal == "" || !single(r, "X-Zhinian-Preview", seal) {
			fail(w, 400, "invalid")
			return
		}
		if err := s.App.BeginChatBody(ctx, session, grant, seal); err != nil {
			businessReply(w, 202, nil, err)
			return
		}
		var c app.ChatSubmission
		if !s.command(w, r, &c) {
			return
		}
		if c.Session != session || c.Intake != grant || c.Ticket.Seal != seal {
			fail(w, 403, "denied")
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

// 会话号和接收许可不能从尚未获准读取的正文中提取。
func chatBody(r *http.Request) (string, string, bool) {
	session, grant := r.Header.Get("X-Zhinian-Chat"), r.Header.Get("X-Zhinian-Upload")
	return session, grant, session != "" && grant != "" && single(r, "X-Zhinian-Chat", session) && single(r, "X-Zhinian-Upload", grant)
}
