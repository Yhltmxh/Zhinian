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
	if r.Method == "GET" && r.URL.Path == "/api/ime/history" {
		h, err := s.App.ListIME(ctx)
		s.sendReading(w, r, h, err)
		return
	}
	if r.Method == "GET" && r.URL.Path == "/api/ime/model-jobs" {
		v, err := s.App.ListModelJobs(ctx)
		s.sendReading(w, r, v, err)
		return
	}
	if r.Method != "POST" {
		fail(w, 404, "missing")
		return
	}
	switch r.URL.Path {
	case "/api/ime/notes":
		var q app.IMENoteList
		if !s.command(w, r, &q) {
			return
		}
		v, err := s.App.ListIMENotes(ctx, q)
		s.sendReading(w, r, v, err)
	case "/api/ime/fields":
		var q app.IMENote
		if !s.command(w, r, &q) {
			return
		}
		v, err := s.App.IMENoteFields(ctx, q)
		s.sendReading(w, r, v, err)
	case "/api/ime/allow-field":
		var c app.IMEFieldPermit
		if !s.command(w, r, &c) {
			return
		}
		receipt, err := s.App.AllowIMEField(ctx, c)
		businessReply(w, 200, receipt, err)
	case "/api/ime/candidates":
		var q app.IMECandidateQuery
		if !s.command(w, r, &q) {
			return
		}
		v, err := s.App.IMECandidates(ctx, q)
		s.sendReading(w, r, v, err)
	case "/api/ime/save-result":
		var c app.IMEResultPermit
		if !s.command(w, r, &c) {
			return
		}
		receipt, err := s.App.SaveIMEResult(ctx, c)
		businessReply(w, 200, receipt, err)
	case "/api/ime/read-result":
		var c app.IMEResultPermit
		if !s.command(w, r, &c) {
			return
		}
		receipt, err := s.App.AllowIMEResult(ctx, c)
		businessReply(w, 200, receipt, err)
	case "/api/ime/review":
		var c app.IMEReview
		if !s.command(w, r, &c) {
			return
		}
		receipt, err := s.App.ReviewIME(ctx, c)
		businessReply(w, 200, receipt, err)
	case "/api/ime/check-sources":
		var q app.IMESourceCheck
		if !s.command(w, r, &q) {
			return
		}
		// 只回本次核实的修订，不交付版本内容、建议或任何凭据。
		head, err := s.App.CheckIMESources(ctx, q)
		businessReply(w, 200, head, err)
	case "/api/ime/model-jobs":
		var c app.ModelSubmission
		if !s.command(w, r, &c) {
			return
		}
		j, err := s.App.SubmitModel(ctx, c)
		businessReply(w, 202, j, err)
	case "/api/ime/model-cancel":
		var c app.ModelCancellation
		if !s.command(w, r, &c) {
			return
		}
		j, err := s.App.CancelModel(ctx, c)
		businessReply(w, 200, j, err)
	case "/api/ime/model-candidates":
		var q app.ModelReview
		if !s.command(w, r, &q) {
			return
		}
		v, err := s.App.ModelCandidates(ctx, q)
		s.sendReading(w, r, v, err)
	case "/api/ime/model-approve":
		var c app.ModelApproval
		if !s.command(w, r, &c) {
			return
		}
		receipt, err := s.App.ApproveModel(ctx, c)
		businessReply(w, 200, receipt, err)
	case "/api/ime/model-preview":
		var q app.IMEMaterials
		if !s.command(w, r, &q) {
			return
		}
		v, err := s.App.PreviewModel(ctx, q)
		s.sendReading(w, r, v, err)
	case "/api/ime/materials":
		var q app.IMEMaterials
		if !s.command(w, r, &q) {
			return
		}
		v, err := s.App.PreviewIMENote(ctx, q)
		s.sendReading(w, r, v, err)
	case "/api/ime/exports/list":
		// 核查成品可能为原任务补记暂停，须像提交一样验证同源和严格空命令。
		if !s.command(w, r, &struct{}{}) {
			return
		}
		p, err := s.App.ListIMEExports(ctx)
		s.sendReading(w, r, p, err)
	case "/api/ime/exports/preview":
		var q app.IMEExportQuery
		if !s.command(w, r, &q) {
			return
		}
		v, err := s.App.PreviewIMEExport(ctx, q)
		s.sendReading(w, r, v, err)
	case "/api/ime/exports":
		var cmd app.IMEExportCommand
		if !s.command(w, r, &cmd) {
			return
		}
		j, err := s.App.SubmitIMEExport(ctx, cmd)
		businessReply(w, 202, j, err)
	case "/api/ime/exports/cancel":
		var cmd app.IMEExportCancel
		if !s.command(w, r, &cmd) {
			return
		}
		j, err := s.App.CancelIMEExport(ctx, cmd)
		businessReply(w, 200, j, err)
	case "/api/ime/save":
		var cmd app.IMESave
		if !s.command(w, r, &cmd) {
			return
		}
		saved, err := s.App.SaveIME(ctx, cmd)
		businessReply(w, 200, saved, err)
	case "/api/ime/read":
		var cmd app.IMERead
		if !s.command(w, r, &cmd) {
			return
		}
		receipt, err := s.App.AllowIMERead(ctx, cmd)
		businessReply(w, 200, receipt, err)
	case "/api/ime/compare":
		var q app.IMECompare
		if !s.command(w, r, &q) {
			return
		}
		comparison, err := s.App.CompareIME(ctx, q)
		s.sendReading(w, r, comparison, err)
	case "/api/ime/open":
		var q app.IMERef
		if !s.command(w, r, &q) {
			return
		}
		view, err := s.App.OpenIME(ctx, q)
		s.sendReading(w, r, view, err)
	case "/api/ime/prepare":
		var cmd app.IMEPrepare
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
