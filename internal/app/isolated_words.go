package app

import (
	"context"
	"errors"
	"slices"

	"github.com/Yhltmxh/Zhinian/internal/distill"
	"github.com/Yhltmxh/Zhinian/internal/ime"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 只供模型入口在提交锁内查重。由原任务和结果所有者共同确认发布，不读取候选。
func (a *App) wordPublication(s policy.Status) func(model.ResponseRef) bool {
	return func(ref model.ResponseRef) bool {
		r, err := a.readModel(ref.Job)
		if err != nil || r.Recipient.Mode != "isolated" || r.Job.Approval != ref.Approval || r.Result != ref.Result {
			return false
		}
		b, err := distill.WordObjectRef(r.Result, r.WordRecord)
		return err == nil && b.PublishedObject(a.data, s)
	}
}

// 先核对原尝试和选材。结果已保存时只认正式结果，未另批阅读时只返回申请许可所需的编号。
// 没有正式结果才可使用仍在期限内的暂存，必须重建原清单，不得换成演示样本或当前设置。
func (a *App) isolatedWords(ctx context.Context, in modelInput, r modelRecord) (distill.WordBatch, error) {
	empty := distill.WordBatch{}
	if a.trial == nil || r.Recipient.Mode != "isolated" || r.Job.Cancelled {
		return empty, ErrDenied
	}
	q := in.request(r.Recipient)
	plan, err := q.Plan()
	if err != nil || !slices.Equal(plan.Evidence(), r.Evidence) {
		return empty, ErrConflict
	}
	result, err := q.ResultKey()
	if err != nil || result != r.Result {
		return empty, ErrConflict
	}
	q.Job, q.Approval = r.Job.ID, r.Job.Approval
	out, err := model.Lookup(a.data, q.Job, q.Approval, r.Result)
	if err != nil || out.State != "received" {
		return empty, ErrStorage
	}
	inputs := make([]distill.WordInput, len(in.fields))
	for i, f := range in.fields {
		inputs[i] = distill.WordInput{Field: f.Kind, Text: f.Text, Evidence: r.Evidence[i]}
	}
	if r.WordRecord != "" {
		ref, e := distill.WordObjectRef(result, r.WordRecord)
		if e != nil {
			return empty, ErrStorage
		}
		saved, e := ref.Saved(a.data)
		if e != nil {
			return empty, ErrStorage
		}
		if saved {
			if _, known := in.status.ResultStore("offline", r.WordRecord); !known {
				return empty, ErrStorage
			}
			read := in.status.ReadGrant("ime-result", "offline", r.WordRecord)
			if read == "" {
				return ref, nil
			}
			b, e := ref.OpenObject(ctx, a.data, a.policy, read, inputs, out.AnswerDigest())
			if e != nil {
				return empty, permissionError(e)
			}
			if _, ok := ime.Review(nil, candidateRows(b, nil)); !ok {
				return empty, ErrStorage
			}
			return b, nil
		}
	}
	if !out.Staged {
		return empty, ErrDenied
	}
	answer, stage, err := model.ReadResponse(ctx, a.data, a.policy, q)
	if err != nil {
		return empty, permissionError(err)
	}
	if !out.Matches(answer) {
		return empty, ErrStorage
	}
	b, err := distill.ExtractWordObject(inputs, []byte(answer), result, stage)
	if err != nil {
		return empty, ErrInvalid
	}
	if _, ok := ime.Review(nil, candidateRows(b, nil)); !ok {
		return empty, ErrInvalid
	}
	if r.WordRecord != "" && r.WordRecord != b.Record() {
		return empty, ErrStorage
	}
	return b, nil
}

// 回执已落稳后不再取得派发许可。校验完成只保留指纹，等待用户另行保存，执行循环可以领取下一项。
func (a *App) settleWords(ctx context.Context, r *modelRecord, out model.Outcome) (string, error) {
	// 原任务仍停在校验之前，没有进入可批准保存的待审状态。
	if out.NeedsCheck {
		if r.WordRecord != "" || r.Job.State != "running" {
			return "", ErrStorage
		}
		return "invalid", modelError(model.DiscardWords(a.data, r.Job.ID, r.Job.Approval, r.Result, "stage"))
	}
	err := a.withModelInput(ctx, r.Selection, func(in modelInput) error {
		batch, e := a.isolatedWords(ctx, in, *r)
		if e == nil {
			r.WordRecord = batch.Record()
		}
		return e
	})
	if err == nil {
		return "waiting_review", nil
	}
	if wordCheckInterrupted(err) || ctx.Err() != nil {
		return "", err
	}
	if errors.Is(err, ErrInvalid) {
		err = model.Reject(a.data, r.Job.ID, r.Job.Approval, r.Result)
	} else {
		s, e := a.policy.Status()
		if e != nil {
			return "", permissionError(e)
		}
		err = model.DiscardWords(a.data, r.Job.ID, r.Job.Approval, r.Result, wordDiscardReason(*r, out, s, true))
	}
	if err != nil {
		return "", modelError(err)
	}
	return "invalid", nil
}

// 提交结果后立即撤下两代暂存。调用方持任务锁，续办时不能因缺少读权而读取结果正文。
func (a *App) releaseWords(r modelRecord) error {
	out, err := a.recoverResponse(r.Job, r.Result)
	if err != nil || out.State != "received" {
		return ErrStorage
	}
	if !out.Staged && !out.NeedsCheck {
		return nil
	}
	return modelError(model.ClearResponse(a.data, r.Job.ID, r.Job.Approval, out))
}

// 等待保存时继续检查原件。读取文件不持应用锁，回来时须重新查是否已有正式结果。
// 局部扫描冲突由后续循环核实，不能据此丢弃用户仍可保存的回答。
func (a *App) revisitWords(ctx context.Context, r modelRecord) error {
	check, err := a.checkWordStage(ctx, r, false)
	if !check || err != nil {
		return err
	}
	err = a.withModelInput(ctx, r.Selection, func(in modelInput) error {
		plan, e := in.request(r.Recipient).Plan()
		if e != nil || !slices.Equal(plan.Evidence(), r.Evidence) || !plan.Valid(in.status) {
			return ErrDenied
		}
		return nil
	})
	if err == nil || errors.Is(err, ErrScanning) || errors.Is(err, ErrBackingUp) {
		return nil
	}
	if wordCheckInterrupted(err) || ctx.Err() != nil {
		return err
	}
	_, err = a.checkWordStage(ctx, r, true)
	return err
}

// 返回 true 才需检查尚在期限内的原件。任务锁防止用户在清理暂存时并发保存本批。
func (a *App) checkWordStage(ctx context.Context, want modelRecord, sourceLost bool) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ctx.Err() != nil || a.stopped || a.backup != "" {
		return false, ctx.Err()
	}
	r, err := a.readModel(want.Job.ID)
	if err != nil || r.Job != want.Job {
		return false, err
	}
	out, err := a.recoverResponse(r.Job, r.Result)
	if err != nil {
		return false, modelError(err)
	}
	if out.State == "invalid" {
		_, err = a.saveModel(r, "invalid")
		return false, err
	}
	if !out.Staged && !out.NeedsCheck {
		return false, nil
	}
	s, err := a.policy.Status()
	if err != nil {
		return false, permissionError(err)
	}
	stage, err := a.reviewWordStage(r, out, s, sourceLost)
	return stage == wordStageKept, err
}

type wordStageState uint8

const (
	wordStageDone wordStageState = iota
	wordStageKept
	// 两代暂存均已撤下，正式结果还需独立复查。由清理循环提示，不阻塞其他任务。
	wordStageUnverified
)

// 计时清理与原任务续办共用发布和失权判定，调用方持任务锁。
// 完整回答刚落盘而业务尚未核对时没有结果编号，不替执行者写进度。
func (a *App) reviewWordStage(r modelRecord, out model.Outcome, s policy.Status, sourceLost bool) (wordStageState, error) {
	reason := wordDiscardReason(r, out, s, sourceLost)
	if _, known := s.ResultStore("offline", r.WordRecord); r.WordRecord != "" && known {
		ref, err := distill.WordObjectRef(r.Result, r.WordRecord)
		if err != nil {
			return wordStageDone, ErrStorage
		}
		// 保存决定先于发布。无法核实正式结果时仍执行原期限和撤权，
		// 只撤下暂存，不推断保存失败，原结果恢复后仍可按权核对。
		if ref.PublishedObject(a.data, s) {
			return wordStageDone, modelError(model.ClearResponse(a.data, r.Job.ID, r.Job.Approval, out))
		}
		if out.NeedsCheck {
			return wordStageUnverified, nil
		}
		if reason != "" {
			return wordStageUnverified, modelError(model.WithdrawUnverified(a.data, r.Job.ID, r.Job.Approval, out))
		}
	}
	if reason == "" {
		return wordStageKept, nil
	}
	err := model.DiscardWords(a.data, r.Job.ID, r.Job.Approval, r.Result, reason)
	if err != nil {
		return wordStageDone, modelError(err)
	}
	if r.Job.State == "waiting_review" {
		_, err = a.saveModel(r, "invalid")
	}
	return wordStageDone, err
}

// 无关权限变动可打断扫描。后台须重新取得原件，不能把中断推断为用户拒存或来源丢失。
func wordCheckInterrupted(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, ErrStopped) || errors.Is(err, ErrBackingUp) || errors.Is(err, ErrScanning) || errors.Is(err, ErrStorage)
}

// 已撤下的暂存保留失权原因，其余按取消、暂存权和来源依次核对。单独撤销派发或换钥不改变本机存取权。
func wordDiscardReason(r modelRecord, out model.Outcome, s policy.Status, sourceLost bool) string {
	if out.NeedsCheck {
		return "stage"
	}
	if r.Job.Cancelled {
		return "declined"
	}
	if !out.MayKeep(s, r.Job.Approval) {
		return "stage"
	}
	if sourceLost || !s.HasRead(r.Selection.Read) {
		return "source"
	}
	for _, f := range r.Selection.Fields {
		if !s.HasRead(f.Grant) {
			return "source"
		}
	}
	return ""
}
