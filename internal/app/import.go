package app

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"regexp"
	"slices"

	"github.com/Yhltmxh/Zhinian/internal/archive"
	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ImportCommand 只提交已预检的选择。位置、正文、目标库以及任务初态都在后台确定。
type ImportCommand struct {
	// Decision 是本次永久保存的独立决定。
	Decision
	// PreviewID 指明尚未过期的本机预检。
	PreviewID string `json:"previewId"`
	// Selected 是预检返回的选项标识，顺序同时确定逐项回执顺序。
	Selected []string `json:"selected"`
}

type frozenRecord struct {
	// Ref 在归档交接后继续用于定位原始证据。
	Ref archive.Ref `json:"ref"`
	// Store 绑定本次具体位置、会话和版本，不能据显示标题或序号补输入。
	Store string `json:"store"`
}

type importBatch struct {
	// Command 用于过期或重启后的签收核对，不因处理进度改变。
	Command ImportCommand `json:"command"`
	// Root 是当时实际锁定的资料库身份。
	Root string `json:"root"`
	// Grant 只允许使用本次永久保存决定。
	Grant string `json:"grant"`
	// Records 与选择列表一一对应。
	Records []frozenRecord `json:"records"`
}

var digestID = regexp.MustCompile(`^[0-9a-f]{64}$`)
var grantName = regexp.MustCompile(`^G[0-9a-f]{64}$`)

func (c ImportCommand) valid() bool {
	if !commandKey.MatchString(c.RequestKey) || !digestID.MatchString(c.ExpectedIdentity) || !grantName.MatchString(c.PreviewID) || len(c.Selected) == 0 || len(c.Selected) > 1000 {
		return false
	}
	seen := make(map[string]bool, len(c.Selected))
	for _, id := range c.Selected {
		if !digestID.MatchString(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func (r jobRecord) batch() (importBatch, error) {
	var b importBatch
	if r.Kind != "import" || json.Unmarshal(r.Input, &b, json.RejectUnknownMembers(true)) != nil {
		return b, ErrIsolated
	}
	return b, nil
}

// 保存时与重启时都从冻结清单构造同一条授权命令，不按单项范围近似匹配整批。
func (b importBatch) approval() policy.LocalCommand {
	c := b.Command.command(policy.Store)
	c.Intake = b.Command.PreviewID
	for _, record := range b.Records {
		if c.Source == "" {
			c.Source, c.Collection = record.Ref.Source, record.Ref.Collection
		}
		c.Records = append(c.Records, record.Store)
	}
	return c
}

// validInput 只核对已签收的参数及输入，不从当前授权、页面或库内文件修补损坏项。
func (r jobRecord) validInput() bool {
	if r.Kind == "demo" {
		var messages []jsontext.Value
		return len(r.Items) == 3 && len(r.Material) == 0 && json.Unmarshal(r.Input, &messages) == nil && len(messages) == 3
	}
	b, err := r.batch()
	if err != nil || r.Slow || !b.Command.valid() || b.Command.RequestKey != r.RequestKey ||
		!grantName.MatchString(b.Grant) || !digestID.MatchString(b.Root) || len(r.Material) != len(r.Items) ||
		len(b.Records) != len(r.Items) || len(b.Command.Selected) != len(r.Items) {
		return false
	}
	first := b.Records[0].Ref
	if !policy.KnownSource(first.Source, first.Collection) {
		return false
	}
	for i, record := range b.Records {
		if record.Ref.Source != first.Source || record.Ref.Collection != first.Collection || record.Ref.Scope() != b.Command.Selected[i] || !digestID.MatchString(record.Store) {
			return false
		}
		in := r.Material[i]
		if (in != nil) != r.Items[i].needsMaterial() {
			return false
		}
		if in != nil {
			ref, err := archive.Identify(*in)
			if err != nil || record.Ref != ref || record.Store != ref.StoreScope(in.Location) {
				return false
			}
		}
	}
	return true
}

func (i Item) needsMaterial() bool {
	return i.Outcome == "pending" || i.Outcome == "failed"
}

func importResult(item Item) bool {
	switch item.Outcome {
	case "done":
		return item.Reason == ""
	case "reused":
		return item.Reason == "duplicate"
	case "failed":
		return item.Reason == "permission" || item.Reason == "file_conflict" || item.Reason == "storage" || item.Reason == "invalid"
	default:
		return false
	}
}

// 除了原文还要写冻结清单、逐项状态、取消和暂停回执。超限须在新增保存许可之前拒绝。
const importLimit = local.SnapshotLimit - (3 << 20)

// freeze 仅接收后台已经核验的确切选择，拒绝异源输入。
func (p *selection) freeze(cmd ImportCommand) (jobRecord, importBatch, error) {
	r := jobRecord{Schema: 1, Kind: "import", RequestKey: cmd.RequestKey, State: "queued"}
	b := importBatch{Command: cmd}
	bytesLeft := importLimit
	for _, id := range cmd.Selected {
		in, ok := p.input[id]
		if !ok {
			return r, b, ErrInvalid
		}
		ref, size, err := archive.Measure(in)
		if err != nil || ref.Scope() != id {
			return r, b, ErrInvalid
		}
		if len(b.Records) > 0 && (ref.Source != b.Records[0].Ref.Source || ref.Collection != b.Records[0].Ref.Collection) {
			return r, b, ErrInvalid
		}
		bytesLeft -= size
		if bytesLeft < 0 {
			return r, b, ErrUploadLimit
		}
		store := ref.StoreScope(in.Location)
		b.Records = append(b.Records, frozenRecord{Ref: ref, Store: store})
		r.Material = append(r.Material, &in)
		r.Items = append(r.Items, Item{Outcome: "pending"})
	}
	return r, b, nil
}

// SubmitImport 只在确认保存范围并持久化已选输入后签收。原键重交不依赖临时输入仍在。
// 同一请求键也用于去重永久保存决定，授权成功但签收不明时只能核对原请求。
func (a *App) SubmitImport(ctx context.Context, cmd ImportCommand) (Job, error) {
	cmd.Selected = slices.Clone(cmd.Selected)
	if !cmd.valid() {
		return Job{}, ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return Job{}, ErrStopped
	}
	if err := ctx.Err(); err != nil {
		return Job{}, err
	}
	old, job, err := a.load(jobID(cmd.RequestKey))
	if err == nil {
		b, err := old.batch()
		if err != nil || b.Command.Decision != cmd.Decision || b.Command.PreviewID != cmd.PreviewID || !slices.Equal(b.Command.Selected, cmd.Selected) {
			return Job{}, ErrConflict
		}
		return job, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return Job{}, err
	}
	if a.backup != "" {
		return Job{}, ErrBackingUp
	}
	p, err := a.selection(cmd.PreviewID)
	if err != nil {
		return Job{}, err
	}
	r, b, err := p.freeze(cmd)
	if err != nil {
		return Job{}, err
	}
	c := b.approval()
	receipt, _, err := a.policy.Decide(ctx, c)
	if err != nil {
		return Job{}, permissionError(err)
	}
	b.Grant = receipt.ID
	if receipt.Revoked {
		return Job{}, ErrDenied
	}
	b.Root, err = a.archive.Target(ctx, b.Grant, *r.Material[0])
	if err != nil {
		return Job{}, permissionError(err)
	}
	r.Input, err = json.Marshal(b)
	if err != nil {
		return Job{}, ErrInvalid
	}
	r.Hash = r.fingerprint()
	// 与撤销共用同一短锁，确认整个签收范围。永久许可生效不表示任务已经接单。
	unlock, err := a.policy.AcquireStore(ctx, b.Grant, c)
	if err != nil {
		return Job{}, permissionError(err)
	}
	job, err = a.enqueue(ctx, r)
	unlock()
	if err == nil {
		a.dropPreview(cmd.PreviewID)
	}
	return job, err
}

func (r jobRecord) saveRequest(b importBatch, index int) archive.SaveRequest {
	return archive.SaveRequest{Input: *r.Material[index], Grant: b.Grant, Root: b.Root}
}

// 调用方从核对回执到保存进度一直持有应用锁。核对本身可能补齐映射，后续发布也可能
// 已留下新版本却未能保存任务进度。必须在第一步就让此前的选样失效。
func (a *App) confirmImport(ctx context.Context, request archive.SaveRequest) (bool, error) {
	a.importVersion++
	return a.archive.Confirmed(ctx, request)
}

// 取消前只修正已在下游完成的首个待办项，不能顺带执行尚未开始的写入。
// 单执行循环必须先提交本项进度才会启动下一项，因此最多有一条未回写的成功记录。
func (a *App) recoverImport(ctx context.Context, r jobRecord, j Job) error {
	if r.Kind != "import" || r.State != "running" && r.State != "paused" {
		return nil
	}
	b, err := r.batch()
	i := nextItem(r.Items)
	if err != nil || i < 0 || r.Material[i] == nil {
		return ErrIsolated
	}
	confirmed, err := a.confirmImport(ctx, r.saveRequest(b, i))
	if err != nil {
		return ErrStorage
	}
	if !confirmed {
		return nil
	}
	if r.State == "paused" {
		h := &r.Holds[len(r.Holds)-1]
		if h.Reconciled != 0 {
			return ErrIsolated
		}
		h.Reconciled = j.Revision
	}
	r.record(i, Item{Outcome: "done"})
	if _, err := a.save(r, j.Revision); err != nil {
		return err
	}
	return ErrConflict
}

// archiveItem 从已核对的待办清单取一条原文。单项目标冲突或许可失效只影响此项。
// 停服中断时保留待办。原文已提交时仍需记录结果，不能按客户端连接状态判断成败。
func (a *App) archiveItem(ctx context.Context, r jobRecord, index int) (Item, error) {
	b, err := r.batch()
	if err != nil || r.Material[index] == nil {
		return Item{}, ErrIsolated
	}
	request := r.saveRequest(b, index)
	done, err := a.confirmImport(ctx, request)
	// 暂存已移走但没有回执时，只能通过有权的 Save 复查目标身份与字节。
	uncertain := errors.Is(err, archive.ErrPending)
	if err != nil && !uncertain {
		if errors.Is(err, policy.ErrUnverified) {
			return Item{}, errPolicyUnavailable
		}
		if ctx.Err() != nil {
			return Item{}, ctx.Err()
		}
		return Item{Outcome: "failed", Reason: "storage"}, nil
	} else if done {
		return Item{Outcome: "done"}, nil
	}
	result, err := a.archive.Save(ctx, request)
	switch {
	case err == nil:
		if result.Ref != b.Records[index].Ref {
			return Item{}, ErrIsolated
		}
		if result.Reused {
			return Item{Outcome: "reused", Reason: "duplicate"}, nil
		}
		return Item{Outcome: "done"}, nil
	case ctx.Err() != nil:
		return Item{}, ctx.Err()
	case errors.Is(err, policy.ErrUnverified):
		return Item{}, errPolicyUnavailable
	case uncertain && errors.Is(err, policy.ErrDenied):
		return Item{Outcome: "failed", Reason: "storage"}, nil
	case errors.Is(err, policy.ErrDenied):
		return Item{Outcome: "failed", Reason: "permission"}, nil
	case errors.Is(err, archive.ErrConflict):
		return Item{Outcome: "failed", Reason: "file_conflict"}, nil
	case errors.Is(err, archive.ErrInvalid):
		return Item{Outcome: "failed", Reason: "invalid"}, nil
	default:
		return Item{Outcome: "failed", Reason: "storage"}, nil
	}
}
