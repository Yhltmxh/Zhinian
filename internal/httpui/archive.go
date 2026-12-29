package httpui

import (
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
		// 从磁盘重建清单可能跨过当前页面的配对期限。
		if !s.authenticated(r) {
			fail(w, 401, "session_expired")
			return
		}
		businessReply(w, 200, result, err)
		return
	}
	switch path {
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
		s.sendPreview(w, r, p, err)
	case "/api/imports/examples":
		var cmd app.Decision
		if !s.command(w, r, &cmd) {
			return
		}
		p, err := s.App.PreviewExamples(ctx, cmd)
		s.sendPreview(w, r, p, err)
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
		if !s.authenticated(r) {
			fail(w, 401, "session_expired")
			return
		}
		businessReply(w, 200, result, err)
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
	s.sendPreview(w, r, p, err)
}

// 传输与解析可能跨过配对有效期。过期连接不能获得预检标题、项目和选项。
func (s *Server) sendPreview(w http.ResponseWriter, r *http.Request, p app.Preview, err error) {
	if !s.authenticated(r) {
		fail(w, 401, "session_expired")
		return
	}
	businessReply(w, 200, p, err)
}
