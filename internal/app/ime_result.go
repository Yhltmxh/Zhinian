package app

import (
	"context"
	"encoding/json/v2"
	"errors"

	"github.com/Yhltmxh/Zhinian/internal/distill"
	"github.com/Yhltmxh/Zhinian/internal/library"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 一次原件固定期间核实的步骤、字段和原建议。不得跨交接、跨进程复用。
type imeBatch struct {
	source *library.WordSource
	status policy.Status
	fields []library.WordField
	batch  distill.WordBatch
}

// 在任务锁外完成原件定位和结果计算。成功时由调用者在交接后关闭 source。
func (a *App) pickBatch(ctx context.Context, q IMEInput) (imeBatch, error) {
	a.imePin.Lock()
	defer a.imePin.Unlock()
	return a.pickOne(ctx, q)
}

// 调用者持有 imePin，取得来源后再解释授权内材料。
func (a *App) pickOne(ctx context.Context, q IMEInput) (imeBatch, error) {
	s, err := a.pinOne(ctx, q.Selection.IMENote)
	if err != nil {
		return imeBatch{}, err
	}
	status, err := a.policy.Status()
	if err != nil {
		s.Close()
		return imeBatch{}, permissionError(err)
	}
	result, err := a.batchAt(ctx, s, status, q)
	if err != nil {
		s.Close()
	}
	return result, err
}

func (a *App) batchAt(ctx context.Context, s *library.WordSource, status policy.Status, q IMEInput) (imeBatch, error) {
	fields, batch, err := a.extractWords(ctx, s, status, q)
	// 同键的另一个请求可能恰在取得修订后提交。只读复核一次原选择，不替换任何许可，
	// 不更新调用者命令的预期修订，更不重试保存。真正撤权仍会在原字段上失败。
	if errors.Is(err, ErrDenied) {
		current, e := a.policy.Status()
		if e != nil {
			return imeBatch{}, permissionError(e)
		}
		if current.Head != status.Head {
			status = current
			fields, batch, err = a.extractWords(ctx, s, status, q)
		}
	}
	if err != nil {
		return imeBatch{}, err
	}
	return imeBatch{source: s, status: status, fields: fields, batch: batch}, nil
}

// SaveIMEResult 独立保存一批原建议并允许记录后续决定，不能以此读取或采用。
// 凭原键查回时只核对已落稳的结果，不能靠过期授权补写文件。
func (a *App) SaveIMEResult(ctx context.Context, c IMEResultPermit) (policy.Receipt, error) {
	return a.decideWordResult(ctx, c, policy.Store)
}

// AllowIMEResult 仅为已保存的本批结果登记读权。展示时依然复查所有来源。
func (a *App) AllowIMEResult(ctx context.Context, c IMEResultPermit) (policy.Receipt, error) {
	return a.decideWordResult(ctx, c, policy.Read)
}

func (a *App) decideWordResult(ctx context.Context, c IMEResultPermit, action policy.Action) (policy.Receipt, error) {
	if !commandKey.MatchString(c.RequestKey) || !digestID.MatchString(c.ID) || !digestID.MatchString(c.ExpectedIdentity) {
		return policy.Receipt{}, ErrInvalid
	}
	c.IMEInput = c.IMEInput.clone()
	// policy 在提交新修订前会中止在途扫描。串行到决定落盘，重交即可按原键查回，
	// 无需对被中止的读取自动重试。撤权本身只需取任务锁，随时可以插入。
	a.imePin.Lock()
	defer a.imePin.Unlock()
	picked, err := a.pickOne(ctx, c.IMEInput)
	if err != nil {
		return policy.Receipt{}, err
	}
	defer picked.source.Close()
	return a.commitResult(ctx, c, action, picked)
}

// 保存许可先落稳，再用相同的原件保护提交结果。中断不自动重写。
func (a *App) commitResult(ctx context.Context, c IMEResultPermit, action policy.Action, picked imeBatch) (policy.Receipt, error) {
	if c.ID != picked.batch.Key {
		return policy.Receipt{}, ErrConflict
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return policy.Receipt{}, ErrStopped
	}
	if a.backup != "" {
		return policy.Receipt{}, ErrBackingUp
	}
	batch := picked.batch
	var task modelRecord
	if c.modelResult() && a.protocol() {
		r, e := a.readModel(c.Task)
		if e != nil || r.Recipient.Mode != a.mode() || r.wordAttempt().Mode() != c.Mode || r.Job.State != "waiting_review" || r.Job.Cancelled || r.WordRecord != batch.Record() {
			return policy.Receipt{}, ErrDenied
		}
		task = r
	}
	saved, err := batch.Saved(a.data)
	if err != nil {
		return policy.Receipt{}, ErrStorage
	}
	// 等待任务锁时另一页可能刚刚提交同一决定。复查当前许可，保留原命令的预期修订。
	current, err := a.policy.Status()
	if err != nil {
		return policy.Receipt{}, permissionError(err)
	}
	_, known := current.ResultStore(c.Mode, batch.Record())
	if saved && (!known || task.WordRecord != "" && !batch.PublishedObject(a.data, current)) {
		return policy.Receipt{}, ErrStorage
	}
	if !saved && action == policy.Read {
		return policy.Receipt{}, ErrDenied
	}
	if err = a.checkFields(ctx, picked.source, current.Head, picked.fields, true); err != nil {
		return policy.Receipt{}, err
	}
	raw, err := json.Marshal(c.IMEInput)
	if err != nil {
		return policy.Receipt{}, ErrInvalid
	}
	cmd := c.command(action)
	cmd.WordInput = checksum(raw)
	cmd.Source, cmd.Collection, cmd.Records = "ime-result", c.Mode, []string{batch.Record()}
	receipt, fresh, err := a.policy.Decide(ctx, cmd)
	if err != nil {
		return policy.Receipt{}, permissionError(err)
	}
	if fresh && action == policy.Store {
		if err = a.keepSelection(ctx, cmd, receipt.ID, raw, picked); err != nil {
			return policy.Receipt{}, err
		}
	}
	if !saved {
		if !fresh {
			return policy.Receipt{}, ErrConflict
		}
		if err = batch.Save(ctx, a.data, a.policy, cmd, receipt.ID, picked.source); err != nil {
			return policy.Receipt{}, permissionError(err)
		}
	}
	if task.WordRecord != "" {
		if err = a.releaseWords(task); err != nil {
			return policy.Receipt{}, err
		}
	}
	return receipt, nil
}

// 未保存只给临时预览。保存后未单独授权读取时只能返回状态，不能重复挑词绕过撤销。
func (a *App) resultFor(ctx context.Context, v *IMECandidates, batch distill.WordBatch, status policy.Status) error {
	saved, err := batch.Saved(a.data)
	if err != nil {
		return ErrStorage
	}
	store, known := status.ResultStore(v.Mode, batch.Record())
	read := status.ReadGrant("ime-result", v.Mode, batch.Record())
	if !saved {
		// 有授权而没有结果可能是中断，也可能是原件缺失。只交付状态，必须明确批准恢复。
		v.Interrupted = known
		return nil
	}
	if !known || a.protocol() && v.modelResult() && !batch.PublishedObject(a.data, status) {
		return ErrStorage
	}
	v.Saved, v.Store, v.Read = true, store, read
	if read == "" {
		return nil
	}
	return permissionError(batch.Verify(ctx, a.data, a.policy, read))
}
