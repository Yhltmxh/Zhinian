package httpui

import (
	"context"
	"encoding/json/v2"
	"net/http"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

// models 分开密钥写入与状态查询。等待并发保存时会话可能过期，返回账号别名前再核对。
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
	case r.URL.Path == "/api/settings/model-key":
		if r.Method != http.MethodPost {
			fail(w, 405, "method")
			return
		}
		data, ok := readBody(w, r, 2048)
		if !ok {
			return
		}
		defer clear(data)
		// 单次严格解码，避免把输入送进通用命令的字段副本。零修订、空版本和模式也须明示。
		var form struct {
			// Key 仅用于本次本机保护，不随响应返回。
			Key string `json:"key"`
			// Slot 区分全局与词典专用。
			Slot string `json:"slot"`
			// Expected 是打开表单时看过的版本。
			Expected *string `json:"expected"`
			// Revision 绑定同一份账号设置。
			Revision *uint64 `json:"revision"`
			// Live 隔离合成输入和正式槽。
			Live *bool `json:"live"`
			// Action 正式模式只允许 protect。
			Action string `json:"action"`
		}
		if json.Unmarshal(data, &form, json.RejectUnknownMembers(true)) != nil ||
			form.Expected == nil || form.Revision == nil || form.Live == nil || form.Slot == "" || form.Key == "" || form.Action == "" {
			fail(w, 400, "invalid")
			return
		}
		cmd := app.KeyChange{Slot: form.Slot, Action: form.Action, Revision: *form.Revision, Expected: *form.Expected, Live: *form.Live}
		v, err = s.App.EnterModelKey(ctx, cmd, form.Key)
		form.Key = ""
	case credentials && r.Method == http.MethodPost:
		var cmd app.KeyChange
		if !s.command(w, r, &cmd) {
			return
		}
		// 旧版录入命令没有正文，不能打开系统窗口或请求临时的正式凭据。
		if cmd.Live && cmd.Action != "remove" {
			fail(w, 403, "denied")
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
