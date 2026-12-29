package httpui

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"net/http"
	"strings"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

// taskCommand 接受已在入口检查过会话的扁平任务命令。交给业务层之前再查一次会话。
func (s *Server) taskCommand(w http.ResponseWriter, r *http.Request, dst any) bool {
	data, ok := readBody(w, r, 4096)
	if !ok {
		return false
	}
	// null 会被解码为 Go 零值，先检查实际提供的字段，不能将模糊的目标扩大为整批。
	var fields map[string]jsontext.Value
	if json.Unmarshal(data, &fields) != nil || fields == nil || (fields["item"] != nil && fields["all"] != nil) {
		fail(w, 400, "invalid")
		return false
	}
	for _, v := range fields {
		if v.Kind() == 'n' {
			fail(w, 400, "invalid")
			return false
		}
	}
	if json.Unmarshal(data, dst, json.RejectUnknownMembers(true)) != nil {
		fail(w, 400, "invalid")
		return false
	}
	if !s.authenticated(r) {
		fail(w, 401, "session_expired")
		return false
	}
	return true
}

// jobs 只取固定层级的 ID，不把路径片段用于打开文件。
func (s *Server) jobs(w http.ResponseWriter, r *http.Request) {
	if s.App == nil {
		fail(w, 503, "unavailable")
		return
	}
	path := r.URL.Path
	switch {
	case path == "/api/jobs" && r.Method == "GET":
		list, err := s.App.Jobs()
		businessReply(w, 200, list, err)
		return
	case path == "/api/jobs/demo" && r.Method == "POST":
		var cmd app.DemoCommand
		if !s.taskCommand(w, r, &cmd) {
			return
		}
		job, err := s.App.Submit(r.Context(), cmd)
		businessReply(w, 202, job, err)
		return
	}
	if suffix, ok := strings.CutPrefix(path, "/api/jobs/"); ok {
		id, action, extra := strings.Cut(suffix, "/")
		if r.Method == "GET" && !extra {
			job, err := s.App.GetJob(id)
			businessReply(w, 200, job, err)
			return
		}
		if r.Method == "POST" && action == "cancel" {
			var cmd app.CancelCommand
			if !s.taskCommand(w, r, &cmd) {
				return
			}
			job, err := s.App.Cancel(r.Context(), id, cmd)
			businessReply(w, 200, job, err)
			return
		}
	}
	fail(w, 404, "missing")
}

// 只有确认成功才交付业务视图。未知错误不解释为操作未发生，调用者须重新查询。
func businessReply(w http.ResponseWriter, status int, value any, err error) {
	switch {
	case err == nil:
		reply(w, status, value)
	case errors.Is(err, app.ErrInvalid):
		fail(w, 400, "invalid")
	case errors.Is(err, app.ErrNotFound):
		fail(w, 404, "missing")
	case errors.Is(err, app.ErrConflict):
		fail(w, 409, "conflict")
	case errors.Is(err, app.ErrIsolated):
		fail(w, 409, "isolated")
	default:
		fail(w, 503, "unavailable")
	}
}
