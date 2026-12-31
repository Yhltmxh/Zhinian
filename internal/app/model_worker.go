package app

import (
	"context"
	"errors"
	"slices"

	"github.com/Yhltmxh/Zhinian/internal/model"
)

// 用于撤销在途等待。接管后的取消不代表服务没有收到，仍按原尝试保留用量。
type modelFlight struct {
	approval  string
	selection IMEMaterials
	cancel    context.CancelFunc
}

func (f modelFlight) includes(grant string) bool {
	if grant == f.approval || grant == f.selection.Read {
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
	if !a.imeDemo {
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
		if r.Job.State != "queued" && r.Job.State != "running" {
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
		r, err = a.saveModel(r, "running")
		if err != nil {
			a.mu.Unlock()
			return err
		}
	}
	work, cancel := context.WithCancel(ctx)
	a.inFlight = modelFlight{approval: r.Job.Approval, selection: r.Selection, cancel: cancel}
	a.mu.Unlock()

	state, err := a.modelStep(ctx, work, r, fresh)
	cancel()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.inFlight = modelFlight{}
	if err != nil {
		return err
	}
	// 等待期间取消可以先落稳。只在最新进度上结算，保留该决定及其原键。
	current, err = a.readModel(r.Job.ID)
	if err != nil {
		return err
	}
	if current.Job.State != "running" {
		return ErrConflict
	}
	_, err = a.saveModel(current, state)
	return err
}

// 接管前使用原批次许可和固定的接收方。释放应用锁以允许撤销，原件仍由 withModelInput 持有。
// Call 仅同步交接，不等待响应；返回的等待函数须在所有原件和锁释放后调用。
func (a *App) handoffModel(ctx context.Context, r modelRecord) (model.Wait, error) {
	var wait model.Wait
	err := a.withModelInput(ctx, r.Selection, func(in modelInput) error {
		if !a.sampleFields(in.fields) {
			return ErrDenied
		}
		if err := a.checkModelHistory(ctx); err != nil {
			return err
		}
		q := in.request(r.Recipient)
		result, err := q.ResultKey()
		if err != nil || result != r.Result {
			return ErrConflict
		}
		q.Job, q.Approval = r.Job.ID, r.Job.Approval
		transfer := a.transfer
		if transfer == nil {
			transfer = model.Fixed(a.offlineAnswer())
		}
		a.mu.Unlock()
		defer a.mu.Lock()
		wait, err = model.Call(ctx, a.data, a.policy, q, transfer)
		return err
	})
	return wait, err
}

func (a *App) modelStep(ctx, work context.Context, r modelRecord, fresh bool) (string, error) {
	var dispatchErr error
	if fresh {
		wait, err := a.handoffModel(work, r)
		if err == nil {
			// 即便已经撤销，仍由同一次接管收尾。等待实现可以尽力取消，不得自动重试。
			_, err = wait(work)
		}
		dispatchErr = err
	}
	outcome, err := model.Recover(a.data, r.Job.ID, r.Job.Approval, r.Result)
	if err != nil {
		return "", modelError(err)
	}
	switch outcome.State {
	case "":
		// 只有原调用明确在交接前拒绝，才有未发送的现场依据。重启不能凭目录缺失下结论。
		if !fresh || errors.Is(dispatchErr, model.ErrStorage) || errors.Is(dispatchErr, ErrStorage) {
			return "unverified", nil
		}
		if errors.Is(dispatchErr, model.ErrPending) || errors.Is(dispatchErr, model.ErrConflict) {
			return "paused", nil
		}
		return "not_sent", nil
	case "received":
		// 用后台上下文重新核对本地阅读。只撤销派发不影响仍可核实的完整结果。
		err = a.withModelInput(ctx, r.Selection, func(in modelInput) error {
			_, err := a.offlineWords(in, r)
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
