package httpui

import (
	"context"
	"net/http"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

// reminders 只接受当前工作台的读取和明确开关命令。等待锁或写入期间会话可能到期，
// 交付前再次核实。结果不明时下一次查询仍以本机保存值为准。
func (s *Server) reminders(w http.ResponseWriter, r *http.Request) {
	if s.App == nil {
		fail(w, 503, "unavailable")
		return
	}
	var cmd app.ReminderCommand
	if r.Method == http.MethodPost && !s.command(w, r, &cmd) {
		return
	}
	end, ok := s.session(r)
	if !ok {
		fail(w, 401, "session_expired")
		return
	}
	ctx, cancel := context.WithDeadline(r.Context(), end)
	defer cancel()
	var v app.ReminderSettings
	var err error
	if r.Method == http.MethodPost {
		v, err = s.App.SetReminders(ctx, cmd)
	} else {
		v, err = s.App.Reminders(ctx)
	}
	if !s.authenticated(r) {
		fail(w, 401, "session_expired")
		return
	}
	businessReply(w, 200, v, err)
}
