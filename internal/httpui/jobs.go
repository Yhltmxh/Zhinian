package httpui

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"net/http"
	"strings"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

// command 接受已在入口检查过会话的操作命令。交给业务层之前再查一次会话。
func (s *Server) command(w http.ResponseWriter, r *http.Request, dst any) bool {
	limit := int64(4096)
	switch dst.(type) {
	case *app.ChatQuery, *app.ChatSubmission:
		// 用户单句最多 64 KiB，另留有序引用、票据和 JSON 转义空间。
		limit = 256 << 10
	case *app.DictionaryReview, *app.DictionaryQuestion, *app.EditCommand:
		// 仅接收本句、临时核对号及本地引用。按最大候选字段数量留足票据与 JSON 转义长度。
		limit = 32 << 10
	case *app.IMESourceCheck:
		// 本页临时票是整表输入的子集，允许的字节数不超过一次词表预览。
		limit = app.MaxIMEBytes
	case *app.IMEMaterials, *app.ModelSubmission, *app.ModelApproval, *app.IMECandidateQuery, *app.IMEResultPermit, *app.IMEReview:
		// 标题和至多 64 个标签各带字段与用途编号。
		limit = 16 << 10
	case *app.SampleQuery:
		// 各容纳 1000 条入选和临时排除的选择，以及当前圈选参数。
		limit = 192 << 10
	case *app.ImportCommand, *app.ReadCommand:
		// 最多 1000 个选项，留出 JSON 分隔符与决定字段的空间。
		limit = 96 << 10
	}
	data, ok := readBody(w, r, limit)
	if !ok {
		return false
	}
	// null 会被解码为 Go 零值，先检查实际提供的字段，不能将模糊的目标扩大为整批。
	var fields map[string]jsontext.Value
	if json.Unmarshal(data, &fields) != nil || fields == nil || (fields["item"] != nil && fields["all"] != nil) {
		fail(w, 400, "invalid")
		return false
	}
	var required []string
	switch dst.(type) {
	case *app.ChatQuery, *app.ChatSubmission:
		required = []string{"intake", "session", "revision", "question", "history"}
		if fields["history"].Kind() != '[' {
			fail(w, 400, "invalid")
			return false
		}
		if _, ok := dst.(*app.ChatSubmission); ok {
			required = append(required, "scope", "ticket", "dispatch")
		}
	case *app.IMECandidateQuery, *app.ModelReview:
		// 空表版本号和未批准对照都要明确提供。null 编码不能解释成有意清空。
		var against map[string]jsontext.Value
		if json.Unmarshal(fields["against"], &against) != nil || against["version"].Kind() != '0' || against["read"].Kind() != '"' {
			fail(w, 400, "invalid")
			return false
		}
		if raw := fields["codes"]; raw != nil {
			var codes []jsontext.Value
			if json.Unmarshal(raw, &codes) != nil {
				fail(w, 400, "invalid")
				return false
			}
			for _, c := range codes {
				if c.Kind() != '"' {
					fail(w, 400, "invalid")
					return false
				}
			}
		}
		if _, ok := dst.(*app.ModelReview); ok {
			required = []string{"job", "against"}
		} else {
			required = []string{"selection", "mode", "against"}
		}
	case *app.ModelSubmission:
		required = []string{"requestKey", "selection", "ticket", "simulation", "scope", "dispatch"}
	case *app.ModelCancellation:
		required = []string{"requestKey", "job", "expectedRevision"}
	case *app.IMEResultPermit:
		required = []string{"selection", "mode", "id", "requestKey"}
	case *app.IMEReview:
		required = []string{"selection", "mode", "id", "read", "store", "item", "revision", "choice", "requestKey"}
	case *app.IMESourceCheck:
		required = []string{"versions", "tickets"}
	case *app.IMEPrepare:
		required = []string{"base"}
	case *app.IMESave:
		required = []string{"keep"}
		if fields["edit"] != nil || fields["check"] != nil {
			required = append(required, "edit", "check")
			var ref app.EditRef
			if json.Unmarshal(fields["edit"], &ref) != nil || ref.ID == "" || ref.Session == "" || ref.Revision == 0 || fields["check"].Kind() != '"' {
				fail(w, 400, "invalid")
				return false
			}
		}
	case *app.IMEExportQuery, *app.IMEExportCommand:
		// 空的上次回执和部署基准也要明示，不能因漏传退回首次导出。
		required = []string{"revision", "output", "target", "last", "mode", "baseline"}
		if _, ok := dst.(*app.IMEExportCommand); ok {
			required = append(required, "ticket", "keep")
		}
	case *app.IMECompare:
		required = []string{"revision", "from", "to"}
	case *app.IMERef:
		required = []string{"version", "read"}
	case *app.KeyChange:
		required = []string{"revision", "slot", "expected", "action"}
	case *app.ModelChange:
		// 漏传词典配置不能被当成主动改用全局接收方。只有显式 null 表示沿用。
		var profiles map[string]jsontext.Value
		if json.Unmarshal(fields["profiles"], &profiles) != nil || profiles["dictionary"] == nil {
			fail(w, 400, "invalid")
			return false
		}
		required = []string{"requestKey", "expectedRevision", "profiles"}
	case *app.ReminderCommand:
		// 关闭提醒与首次修改也要明确给出 false 和 0。
		required = []string{"requestKey", "expectedRevision", "enabled"}
	case *app.BackupCommand:
		required = []string{"attachments", "history"}
	case *app.CategoryCommand:
		// 缺字段不能被当成有意撤去分类。
		required = []string{"project", "domain"}
	case *app.SampleQuery:
		// 缺少范围或排除项不能默认为用户要求在所有可读原文中推荐。
		required = []string{"mode", "count", "after", "before", "conversation", "project", "keyword", "priority", "excluded", "selected", "check"}
	}
	for _, name := range required {
		if fields[name] == nil {
			fail(w, 400, "invalid")
			return false
		}
	}
	switch dst.(type) {
	case *app.MaintenanceDecision, *app.EditCommand, *app.EditPrepare, *app.ChatStart, *app.ChatRead, *app.ChatSubmission, *app.ModelSubmission, *app.ModelApproval, *app.IMEFieldPermit, *app.IMEResultPermit, *app.IMEPrepare, *app.IMESave, *app.IMERead, *app.IMEExportQuery, *app.IMEExportCommand, *app.BackupCommand, *app.ReviewBackupCommand, *app.Decision, *app.ImportCommand, *app.ReadCommand, *app.RevokeCommand, *app.UploadCommand, *app.DirectoryCommand, *app.CategoryCommand, *app.RestrictCommand, *app.RemoveRuleCommand, *app.SampleQuery:
		// 修订 0 也必须明确提交，不能把漏传当成同意首次授权。
		if fields["expectedRevision"] == nil || fields["expectedIdentity"] == nil {
			fail(w, 400, "invalid")
			return false
		}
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
	// 显式要求复核预览时不能用空号降为仅检查草稿票。
	if cmd, ok := dst.(*app.IMESourceCheck); ok && fields["preview"] != nil && cmd.Preview == "" {
		fail(w, 400, "invalid")
		return false
	}
	// 两个重建入口按字段出现与否互斥，零值不能把缺失的来源变成主动选空表。
	if cmd, ok := dst.(*app.IMEPrepare); ok {
		from, empty := fields["rebuildFrom"] != nil, fields["rebuildEmpty"] != nil
		if from && empty || from && cmd.RebuildFrom == 0 || empty && !cmd.RebuildEmpty {
			fail(w, 400, "invalid")
			return false
		}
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
		if !s.command(w, r, &cmd) {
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
		if r.Method == "POST" && action == "resume" {
			var cmd app.ResumeCommand
			if !s.command(w, r, &cmd) {
				return
			}
			job, err := s.App.Resume(r.Context(), id, cmd)
			businessReply(w, 200, job, err)
			return
		}
		if r.Method == "POST" && action == "cancel" {
			var cmd app.CancelCommand
			if !s.command(w, r, &cmd) {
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
	case errors.Is(err, app.ErrKeyInput):
		fail(w, 400, "key_input")
	case errors.Is(err, app.ErrKeyProtection):
		fail(w, 409, "key_protection")
	case errors.Is(err, app.ErrInvalid):
		fail(w, 400, "invalid")
	case errors.Is(err, app.ErrDenied):
		fail(w, 403, "denied")
	case errors.Is(err, app.ErrExpired):
		fail(w, 410, "expired")
	case errors.Is(err, app.ErrBackingUp):
		fail(w, 409, "backup_busy")
	case errors.Is(err, app.ErrScanning):
		fail(w, 409, "scanning")
	case errors.Is(err, app.ErrIMETarget):
		fail(w, 409, "ime_target")
	case errors.Is(err, app.ErrIMEFresh):
		fail(w, 409, "ime_fresh")
	case errors.Is(err, app.ErrDirectory):
		fail(w, 503, "directory_unavailable")
	case errors.Is(err, app.ErrDirectoryLimit):
		fail(w, 413, "directory_limit")
	case errors.Is(err, app.ErrChatLength):
		fail(w, 413, "chat_length")
	case errors.Is(err, app.ErrUploadLimit):
		fail(w, 413, "too_large")
	case errors.Is(err, app.ErrUploadFormat):
		fail(w, 422, "export_format")
	case errors.Is(err, app.ErrUploadBusy):
		fail(w, 409, "upload_busy")
	case errors.Is(err, app.ErrCapacity):
		fail(w, 409, "capacity")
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
