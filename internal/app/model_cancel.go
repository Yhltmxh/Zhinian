package app

import (
	"context"

	"github.com/Yhltmxh/Zhinian/internal/model"
)

// ModelCancellation 限定一个模型任务签收号。任务只有一步，可明确取消整批或第一项。
type ModelCancellation struct {
	// Job 对应当前任务清单中的原签收号。
	Job string `json:"job"`
	// CancelCommand 在该任务内按原键、原修订核对。
	CancelCommand
}

// CancelModel 先落稳用户停止决定，再中断当前等待。已接管的请求仍继续核账。
// 待审建议仍有暂存且从未批准保存时才可拒存。已批准后即使正式结果暂时失联，也拒绝迟到的拒存。
// 同键重交只返回现状。此操作不撤销来源、其他任务或本地阅读。
func (a *App) CancelModel(ctx context.Context, c ModelCancellation) (ModelJob, error) {
	if a.mode() == "local" {
		return ModelJob{}, ErrDenied
	}
	if !c.valid() || c.Item > 1 {
		return ModelJob{}, ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return ModelJob{}, ErrStopped
	}
	if err := ctx.Err(); err != nil {
		return ModelJob{}, err
	}
	r, err := a.readModel(c.Job)
	if err != nil {
		return ModelJob{}, err
	}
	if r.Recipient.Mode != a.mode() {
		return ModelJob{}, ErrDenied
	}
	if r.Cancel != nil && *r.Cancel == c.CancelCommand {
		return r.Job.forView(), nil
	}
	decline := a.protocol() && r.Job.State == "waiting_review"
	if r.Cancel != nil || r.Job.Revision != c.ExpectedRevision || !decline && r.Job.State != "queued" && r.Job.State != "running" {
		return ModelJob{}, ErrConflict
	}
	if decline {
		// 保存和清理同样持有任务锁。目录暂时失联时不能把已清理的尝试当作待存。
		out, e := model.Lookup(a.data, r.Job.ID, r.Job.Approval, r.Result)
		if e != nil {
			return ModelJob{}, modelError(e)
		}
		if out.State != "received" || !out.Staged {
			return ModelJob{}, ErrConflict
		}
		s, e := a.policy.Status()
		if e != nil {
			return ModelJob{}, permissionError(e)
		}
		// 保存决定已提交时，结果暂时找不到也不能证明它尚未发布。
		// 保留核对或另批恢复的途径，不能再以旧修订拒存。
		if _, known := s.ResultStore(r.wordAttempt().Mode(), r.WordRecord); known {
			return ModelJob{}, ErrConflict
		}
	}
	// 与同步接管使用同一把锁。若取消先提交，交接就能观察到上下文已取消。
	lock := a.data.CommitLock()
	lock.Lock()
	defer lock.Unlock()
	if err := ctx.Err(); err != nil {
		return ModelJob{}, err
	}
	state := r.Job.State
	if state == "queued" {
		state = "cancelled"
	}
	r.Cancel = &c.CancelCommand
	r.Job.Cancelled = true
	saved, err := a.saveModel(r, state)
	// 落盘结果不明时也应停止在途工作。重查原记录才能确认用户决定是否生效。
	if a.inFlight.approval == r.Job.Approval && a.inFlight.cancel != nil {
		a.inFlight.cancel()
	}
	if decline {
		a.notifyCleanup()
		a.notifyWorker()
	}
	return saved.Job.forView(), err
}
