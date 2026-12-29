package archive

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

// 这里只读取后台进度所需的记录字段。撤销保存或阅读权后仍可核对已经发生的操作，不能借此取得原话。
type confirmation struct {
	// Schema 限定此次读取的回执格式。
	Schema int `json:"schema"`
	// Ref 必须与任务中的会话及版本一致。
	Ref Ref `json:"ref"`
	// Write 用于核实是否为已签收的目标目录和原文操作。
	Write local.SourceWrite `json:"write"`
	// File 是已确认的单文件基线。
	File local.Baseline `json:"file"`
	// CompletedBy 明确哪次决定实际完成了交接。
	CompletedBy string `json:"completedBy"`
}

// Confirmed 核对这次签收的文件回执，必要时只补齐私有归档映射，不触碰资料库或返回原文。
// 已有其他决定的归档不能代替当前任务的进度。未确认不代表文件一定不存在。
func (a *Archive) Confirmed(ctx context.Context, r SaveRequest) (bool, error) {
	if !a.policy.BoundTo(a.data) {
		return false, ErrUnverified
	}
	ref, err := Identify(r.Input)
	if err != nil {
		return false, err
	}
	lock := a.data.CommitLock()
	lock.Lock()
	s, err := a.data.ReadSnapshot("archive", ref.ID)
	// 缺映射时只能在同一提交锁下确认从未登记写入。已有意图不能按未开始处理。
	if errors.Is(err, os.ErrNotExist) && !a.data.UnusedWrite(ref.operation()) {
		err = ErrUnverified
	}
	lock.Unlock()
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	var c confirmation
	if err != nil || json.Unmarshal(s.Body, &c) != nil || c.Schema != 1 && c.Schema != currentSchema || c.Ref.ID != ref.ID {
		return false, ErrUnverified
	}
	if c.CompletedBy == "" && s.Revision == 1 && c.Ref == ref && c.Write.Root == r.Root {
		return a.completeReceipt(ctx, r, c)
	}
	if c.CompletedBy != r.Grant {
		return false, nil
	}
	exists, err := a.policy.RecordedStore(ctx, ref.store(r.Grant, r.Input.Location))
	if err != nil || !exists {
		return false, err
	}
	if s.Revision != 2 || c.Ref != ref || c.Write.Operation != ref.operation() || c.Write.Path != ref.path() ||
		c.Write.Root != r.Root || c.Write.Record != ref.Scope() || !hashID.MatchString(c.File.Identity) || !a.data.MatchesPublication(c.Write, c.File, c.CompletedBy, readingCopy(r.Input, ref, c.Schema)) {
		return false, ErrUnverified
	}
	return true, nil
}

// 文件已确认、映射尚未更新时，只能按文件回执的原决定补记。撤销不抹去已发生的交接，
// 也不能据旧许可查看资料库、暂存文件或发起一次新的发布。
func (a *Archive) completeReceipt(ctx context.Context, r SaveRequest, c confirmation) (bool, error) {
	ref := c.Ref
	if c.Write.Operation != ref.operation() || c.Write.Path != ref.path() || c.Write.Record != ref.Scope() || c.File != (local.Baseline{}) {
		return false, ErrUnverified
	}
	body := readingCopy(r.Input, ref, c.Schema)
	base, grant, err := a.data.Publication(c.Write, body)
	if errors.Is(err, local.ErrMoveUnknown) {
		return false, ErrPending
	}
	if err != nil {
		return false, ErrUnverified
	}
	if grant == "" || grant != r.Grant {
		return false, nil
	}
	exists, err := a.policy.RecordedStore(ctx, ref.store(grant, r.Input.Location))
	if err != nil || !exists {
		return false, err
	}

	lock := a.data.CommitLock()
	lock.Lock()
	defer lock.Unlock()
	current, err := a.load(ref)
	if err != nil || current.Write != c.Write || !hashID.MatchString(base.Identity) {
		return false, ErrUnverified
	}
	if current.CompletedBy != "" {
		return current.CompletedBy == grant, nil
	}
	if !a.data.MatchesPublication(current.Write, base, grant, body) {
		return false, ErrUnverified
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	current.File, current.CompletedBy = base, grant
	if err := a.persist(current, 1); err != nil {
		return false, err
	}
	return true, nil
}

// 在已核对的提交锁内登记实际文件决定。即使当前操作者已换批，也不能把先前
// 已成功发布的文件算作本次新建。暂无回执时保持未完成，交给持有当前许可的执行者。
func (a *Archive) recordPublished(ctx context.Context, e *evidence, body []byte) error {
	base, grant, err := a.data.Publication(e.Write, body)
	if errors.Is(err, local.ErrMoveUnknown) {
		return nil
	}
	if err != nil {
		return ErrUnverified
	}
	if grant == "" {
		return nil
	}
	if !grantID.MatchString(grant) || !hashID.MatchString(base.Identity) {
		return ErrUnverified
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	e.File, e.CompletedBy = base, grant
	return a.persist(*e, 1)
}
