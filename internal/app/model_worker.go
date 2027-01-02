package app

import (
	"context"
	"errors"
	"slices"

	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 用于撤销在途等待。接管后的取消不代表服务没有收到，仍按原尝试保留用量。
type modelFlight struct {
	approval string
	// recipient 用于在设置或凭据失效后只中断对应传输。
	recipient model.Recipient
	// chatRead 与 chatStore 在单轮问答有效期间用于响应会话撤权。
	chatRead, chatStore string
	selection           IMEMaterials
	cancel              context.CancelFunc
	// stopTransport 仅中止网络等待，完整交给本机的回执仍按任务与暂存权限处理。
	stopTransport context.CancelFunc
	// stream 只在正式问答流式传输期间持有，结束时随本轮清除。
	stream *chatStream
}

// 调用方持任务锁。原任务取消时会一并结束等待，单独撤派发只中止尚未完成的传输。
func (a *App) startFlight(work context.Context, f modelFlight) context.Context {
	wait := work
	if a.protocol() {
		wait, f.stopTransport = context.WithCancel(work)
	}
	a.inFlight = f
	return wait
}

func (f modelFlight) includes(grant string) bool {
	if grant == f.approval || grant == policy.ResponseGrant(f.approval) || grant == f.selection.Read || grant == f.chatRead || grant == f.chatStore {
		return true
	}
	for _, field := range f.selection.Fields {
		if field.Grant == grant {
			return true
		}
	}
	return false
}

func (a *App) offlineAnswer() string {
	if a.fixture != "" {
		return a.fixture
	}
	return exampleAnswer
}

// 唯一后台按签收顺序办理。遇到已在运行的任务只查证据，绝不重新进入派发。
func (a *App) runModels(ctx context.Context) error {
	if a.mode() == "local" {
		return nil
	}
	a.mu.Lock()
	if a.stopped || a.backup != "" || a.inFlight.cancel != nil {
		a.mu.Unlock()
		return nil
	}
	list, err := a.modelRecords(ctx)
	a.mu.Unlock()
	if err != nil {
		return err
	}
	for _, r := range slices.Backward(list) {
		if r.Recipient.Mode != a.mode() {
			continue
		}
		switch r.Job.State {
		case "queued", "running", "unverified":
		case "waiting_review":
			if a.protocol() {
				if err := a.revisitWords(ctx, r); err != nil {
					return err
				}
			}
			continue
		case "restricted":
			// 重选后作废原回执与更新进度之间中断，仅补记已判定的失败。
			o, err := model.Lookup(a.data, r.Job.ID, r.Job.Approval, r.Result)
			if err != nil || o.State != "invalid" {
				continue
			}
		default:
			continue
		}
		if err := a.processModel(ctx, r); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) processModel(ctx context.Context, r modelRecord) error {
	a.mu.Lock()
	if a.stopped || a.backup != "" || a.inFlight.cancel != nil || ctx.Err() != nil {
		a.mu.Unlock()
		return ctx.Err()
	}
	current, err := a.readModel(r.Job.ID)
	if err != nil || current.Job != r.Job {
		a.mu.Unlock()
		return err
	}
	fresh := r.Job.State == "queued"
	if fresh {
		if err := a.checkModelHistory(ctx, r.Evidence, r.Recipient); err != nil {
			// 不领取受缺口影响的排队任务。原记录恢复后才可按仍有效的批准办理。
			a.mu.Unlock()
			if errors.Is(err, ErrStorage) {
				return nil
			}
			return err
		}
		r, err = a.saveModel(r, "running")
		if err != nil {
			a.mu.Unlock()
			return err
		}
	}
	work, cancel := context.WithCancel(ctx)
	transport := a.startFlight(work, modelFlight{recipient: r.Recipient, approval: r.Job.Approval, selection: r.Selection, cancel: cancel})
	a.mu.Unlock()

	state, err := a.modelStep(ctx, work, transport, &r, fresh)
	cancel()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.inFlight = modelFlight{}
	if a.protocol() {
		a.notifyCleanup()
		// 等待笔记或回到任务锁前，清理循环可能已按取消或撤权撤下暂存。
		// 以原尝试最终状态结算，不能把旧校验结果交成新的待审任务。
		if (state == "waiting_review" || err != nil) && !a.stopped && ctx.Err() == nil {
			out, e := model.Lookup(a.data, r.Job.ID, r.Job.Approval, r.Result)
			if e != nil {
				return modelError(e)
			}
			if out.State == "invalid" {
				state, err = "invalid", nil
			}
		}
	}
	if err != nil {
		return err
	}
	// 等待期间取消可以先落稳。只在最新进度上结算，保留该决定及其原键。
	current, err = a.readModel(r.Job.ID)
	if err != nil {
		return err
	}
	if current.Job.State != r.Job.State {
		return ErrConflict
	}
	if r.Recipient.Stages() && state == "waiting_review" {
		if current.Job.Cancelled {
			if err = model.DiscardWords(a.data, current.Job.ID, current.Job.Approval, current.Result, "declined"); err != nil {
				return modelError(err)
			}
			state = "invalid"
		} else {
			current.WordRecord = r.WordRecord
		}
	}
	if current.Job.State == state {
		return nil
	}
	_, err = a.saveModel(current, state)
	return err
}

// 接管前使用原批次许可和固定的接收方。释放应用锁以允许撤销，原件仍由 withModelInput 持有。
// Call 仅同步交接，不等待响应；返回的等待函数须在所有原件和锁释放后调用。
func (a *App) handoffModel(ctx context.Context, r modelRecord) (model.Wait, error) {
	var wait model.Wait
	err := a.withModelInput(ctx, r.Selection, func(in modelInput) error {
		if !a.protocol() && !a.sampleFields(in.fields) {
			return ErrDenied
		}
		if err := a.checkModelHistory(ctx, r.Evidence, r.Recipient); err != nil {
			return err
		}
		q := in.request(r.Recipient)
		q.Available = a.responseAvailable
		result, err := q.ResultKey()
		if err != nil || result != r.Result {
			return ErrConflict
		}
		q.Job, q.Approval = r.Job.ID, r.Job.Approval
		var transfer model.Transport
		if a.protocol() {
			transfer = a.transport()
		} else if a.transfer != nil {
			transfer = a.transfer
		} else {
			transfer = model.Fixed(a.offlineAnswer())
		}
		a.mu.Unlock()
		defer a.mu.Lock()
		wait, err = model.Call(ctx, a.data, a.policy, q, transfer)
		return err
	})
	return wait, err
}

func (a *App) modelStep(ctx, work, transport context.Context, r *modelRecord, fresh bool) (string, error) {
	var dispatchErr error
	before := false
	if fresh {
		wait, err := a.handoffModel(work, *r)
		before = err != nil
		if err == nil {
			// 即便已经撤销，仍由同一次接管收尾。等待实现可以尽力取消，不得自动重试。
			_, err = wait(transport)
		}
		dispatchErr = err
	}
	return a.settleModel(ctx, r, before, dispatchErr)
}

// 只把本次调用明确报告的接管前失败当作未发证据。等待完成后即使回执缺失也不能推断未发。
func (a *App) settleModel(ctx context.Context, r *modelRecord, before bool, dispatchErr error) (string, error) {
	outcome, err := a.recoverResponse(r.Job, r.Result)
	if err != nil {
		return "", modelError(err)
	}
	switch outcome.State {
	case "":
		// 只有原调用明确在交接前拒绝，才有未发送的现场依据。重启不能凭目录缺失下结论。
		if !before || errors.Is(dispatchErr, model.ErrStorage) {
			return "unverified", nil
		}
		if errors.Is(dispatchErr, ErrStorage) || errors.Is(dispatchErr, model.ErrPending) || errors.Is(dispatchErr, model.ErrConflict) {
			return "paused", nil
		}
		return "not_sent", nil
	case "received":
		if r.Recipient.Stages() {
			// 先安排原期限，单篇笔记的定位锁可能被其他任务长期占用。
			a.notifyCleanup()
			return a.settleWords(ctx, r, outcome)
		}
		// 用后台上下文重新核对本地阅读。只撤销派发不影响仍可核实的完整结果。
		err = a.withModelInput(ctx, r.Selection, func(in modelInput) error {
			_, err := a.offlineWords(ctx, in, *r)
			return err
		})
		switch {
		case err == nil:
			return "waiting_review", nil
		case errors.Is(err, ErrInvalid):
			if err := model.Reject(a.data, r.Job.ID, r.Job.Approval, r.Result); err != nil {
				return "", modelError(err)
			}
			return "invalid", nil
		case errors.Is(err, ErrBackingUp), errors.Is(err, ErrScanning), errors.Is(err, ErrStorage), ctx.Err() != nil:
			// 不能因一时无法读取而抹掉完整回执，下轮只在本地续验。
			return "", err
		default:
			return "restricted", nil
		}
	default:
		return outcome.State, nil
	}
}
