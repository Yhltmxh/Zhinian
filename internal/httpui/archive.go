package httpui

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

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
		case path == "/api/messages":
			result, err = s.App.Messages(ctx)
		case path == "/api/backups":
			result, err = s.App.Backups(ctx)
		case path == "/api/directories":
			result, err = s.App.Directories(ctx)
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
		s.sendReading(w, r, result, err)
		return
	}
	switch path {
	case "/api/archive/samples":
		var query app.SampleQuery
		if !s.command(w, r, &query) {
			return
		}
		result, err := s.App.Samples(ctx, query)
		s.sendReading(w, r, result, err)
	case "/api/archive/category":
		var cmd app.CategoryCommand
		if !s.command(w, r, &cmd) {
			return
		}
		receipt, err := s.App.SetCategory(ctx, cmd)
		businessReply(w, 200, receipt, err)
	case "/api/archive/restrict":
		var cmd app.RestrictCommand
		if !s.command(w, r, &cmd) {
			return
		}
		receipt, err := s.App.Restrict(ctx, cmd)
		businessReply(w, 200, receipt, err)
	case "/api/archive/remove":
		var cmd app.RemoveRuleCommand
		if !s.command(w, r, &cmd) {
			return
		}
		receipt, err := s.App.RemoveRule(ctx, cmd)
		businessReply(w, 200, receipt, err)
	case "/api/backups":
		var cmd app.BackupCommand
		if !s.command(w, r, &cmd) {
			return
		}
		j, err := s.App.SubmitBackup(ctx, cmd)
		businessReply(w, 202, j, err)
	case "/api/backups/review":
		var cmd app.ReviewBackupCommand
		if !s.command(w, r, &cmd) {
			return
		}
		end, ok := s.session(r)
		if !ok {
			fail(w, 401, "session_expired")
			return
		}
		current, cancel := context.WithDeadline(ctx, end)
		defer cancel()
		err := s.App.ReviewBackup(current, cmd)
		if !s.authenticated(r) {
			fail(w, 401, "session_expired")
			return
		}
		// 只确认记录了用户的决定。执行与校验结果仍须查询原备份。
		businessReply(w, 200, map[string]bool{"reviewed": true}, err)
	case "/api/imports/prepare":
		var cmd app.UploadCommand
		if !s.command(w, r, &cmd) {
			return
		}
		receipt, err := s.App.PrepareUpload(ctx, cmd)
		businessReply(w, 200, receipt, err)
	case "/api/imports/inspect":
		s.upload(w, r)
	case "/api/imports/preview":
		var ticket app.UploadTicket
		if !s.command(w, r, &ticket) {
			return
		}
		p, err := s.App.UploadPreview(ctx, ticket)
		s.sendReading(w, r, p, err)
	case "/api/imports/examples":
		var cmd app.Decision
		if !s.command(w, r, &cmd) {
			return
		}
		p, err := s.App.PreviewExamples(ctx, cmd)
		s.sendReading(w, r, p, err)
	case "/api/imports":
		var cmd app.ImportCommand
		if !s.command(w, r, &cmd) {
			return
		}
		j, err := s.App.SubmitImport(ctx, cmd)
		businessReply(w, 202, j, err)
	case "/api/permissions/directory":
		var cmd app.DirectoryCommand
		if !s.command(w, r, &cmd) {
			return
		}
		receipt, err := s.App.AllowDirectory(ctx, cmd)
		businessReply(w, 200, receipt, err)
	case "/api/directories/scan":
		var cmd app.ScanCommand
		if !s.command(w, r, &cmd) {
			return
		}
		result, err := s.App.ScanDirectory(ctx, cmd)
		s.sendReading(w, r, result, err)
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

// HTTP 层不解析导出。传输控制器负责解除当前的阻塞读取，退出请求时由 net/http 关闭连接。
type uploadBody struct {
	// Reader 是唯一的原始输入流，不拆表单也不接收路径。
	io.Reader
	transport *http.ResponseController
}

// Close 由业务入口在撤销或超时时调用。只终止这一条上传连接，不中断其他页面。
func (b uploadBody) Close() error { return b.transport.SetReadDeadline(time.Now()) }

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	grant, number := r.Header.Get("X-Zhinian-Upload"), r.Header.Get("X-Zhinian-Collection")
	collection, err := strconv.Atoi(number)
	if err != nil || number != strconv.Itoa(collection) || !single(r, "X-Zhinian-Upload", grant) || !single(r, "X-Zhinian-Collection", number) {
		fail(w, 400, "invalid")
		return
	}
	if r.ContentLength > app.MaxUploadBytes {
		fail(w, 413, "too_large")
		return
	}
	ticket := app.UploadTicket{Grant: grant, Collection: collection}
	p, err := s.App.InspectUpload(r.Context(), ticket, uploadBody{Reader: r.Body, transport: http.NewResponseController(w)})
	s.sendReading(w, r, p, err)
}

// 预检标题、目录、原文和许可清单都可能在重建或编码时失效。先完成耗时工作，
// 再确认会话和业务范围。撤权先于移交则丢弃全部内容，移交后慢连接不阻塞撤权。
func (s *Server) sendReading(w http.ResponseWriter, r *http.Request, value any, err error) {
	var data []byte
	if err == nil {
		data, err = json.Marshal(value)
	}
	end, ok := s.session(r)
	if !ok {
		fail(w, 401, "session_expired")
		return
	}
	if err == nil {
		err = s.App.ConfirmDelivery(r.Context(), value)
	}
	if !time.Now().Before(end) {
		fail(w, 401, "session_expired")
		return
	}
	if err != nil {
		businessReply(w, 200, nil, err)
		return
	}
	writeReply(w, 200, data)
}
