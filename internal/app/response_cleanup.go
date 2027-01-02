package app

import (
	"context"
	"errors"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/distill"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 常规后台或独占试调在退出前收回此计时器。它不能领取任务、读原件或派发请求。
// 网络等待和备份都可能超过保留期限，故本机清理只与本批提交串行，不等待任务队列。
func (a *App) watchResponses(parent context.Context) func() {
	ctx, stop := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			delay := a.checkResponses(ctx)
			var alarm <-chan time.Time
			if delay > 0 {
				alarm = time.After(delay)
			}
			select {
			case <-ctx.Done():
				return
			case <-alarm:
			case <-a.cleanup:
			}
		}
	}()
	return func() {
		stop()
		<-done
	}
}

// 单个临时件异常不阻断送达核账。唤醒独立清理循环，统一复核所有遗留项和提示。
func (a *App) recoverResponse(job ModelJob, result string) (model.Outcome, error) {
	out, err := model.Recover(a.data, job.ID, job.Approval, result)
	if out.CleanupPending {
		a.notifyCleanup()
	}
	return out, err
}

func (a *App) notifyCleanup() {
	select {
	case a.cleanup <- struct{}{}:
	default:
	}
}

// 新回执、拒存和撤权即时唤醒。最早到期时重查；异常或仍有暂存时也定期重核，避免错过换授。
func (a *App) checkResponses(ctx context.Context) time.Duration {
	refs, err := model.PendingResponses(ctx, a.data)
	pending := err != nil
	next := time.Now().Add(20 * time.Second)
	for _, ref := range refs {
		if ctx.Err() != nil {
			return 0
		}
		expires, e := a.checkResponse(ctx, ref)
		if e != nil {
			pending = true
		}
		if expires > 0 {
			if deadline := time.Unix(expires, 0); deadline.Before(next) {
				next = deadline
			}
		}
	}
	a.mu.Lock()
	if ctx.Err() == nil {
		a.cleanupPending = pending
	}
	a.mu.Unlock()
	if !pending && len(refs) == 0 {
		return 0
	}
	return max(time.Until(next), time.Millisecond)
}

// 枚举只返回已落稳的回执。再进任务锁复核，不能因原执行者还在等待笔记而延长暂存。
func (a *App) checkResponse(ctx context.Context, ref model.ResponseRef) (int64, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped || ctx.Err() != nil {
		return 0, nil
	}
	s, err := a.policy.Status()
	if err != nil {
		return 0, err
	}
	expires, err := a.checkPublication(ref, s)
	if err != nil {
		// 任务、正式结果或相邻目录暂时不可核，仍按原许可的截止时刻唤醒。
		// 失权后只撤下暂存，不猜测结果是否发布，不能用清理成功掩盖原异常。
		expires = s.ResponseDeadline(ref.Approval, ref.Job)
		if expires == 0 {
			err = errors.Join(err, ref.WithdrawExpired(a.data, a.policy))
		}
	}
	return expires, err
}

// 查重和清理共用原任务的许可条件。仅撤派发不影响本机续验。
func keepChatStage(r chatRecord, out model.Outcome, s policy.Status) bool {
	return !r.Job.Cancelled && out.MayKeep(s, r.Job.Approval) && s.ChatIn(r.Session, r.Recipient.Mode) &&
		s.ChatStore(r.Session) == r.Store && s.ReadGrant("chat", "offline", r.Session) == r.Read
}

// 查重已持有提交锁。清理和恢复从这里进入，在同一把锁内核对上文的消息与原尝试。
func (a *App) chatPublished(r chatRecord, out model.Outcome) (bool, error) {
	lock := a.data.CommitLock()
	lock.Lock()
	defer lock.Unlock()
	s, err := a.policy.StatusLocked()
	if err != nil {
		return false, err
	}
	return a.chatPublishedLocked(r, out, keepChatStage(r, out, s))
}

// 双槽完整不能证明消息属于这轮问答。查重、清理和恢复都要核对本轮的输入及回执。
// 只在有权续验首代时检查选中的上文。失权或已保存后，清理不能依赖上文可读。
func (a *App) chatPublishedLocked(r chatRecord, out model.Outcome, active bool) (bool, error) {
	answer, err := a.turnAnswerLocked(r, active)
	if err != nil || answer != "" && answer != out.AnswerDigest() {
		return false, ErrStorage
	}
	return answer != "", nil
}

// 交接前只查签收时固定的本轮和选中上文，不重读未选会话，也不向调用者返回正文。
func (a *App) turnAnswerLocked(r chatRecord, active bool) (string, error) {
	var verify func(string) bool
	if active {
		verify = func(job string) bool {
			prev, err := a.readChatJob(job)
			if err != nil || prev.Session != r.Session || prev.Seq >= r.Seq || prev.Step != policy.Ask || prev.Recipient.Mode != r.Recipient.Mode || prev.Job.State != "completed" {
				return false
			}
			digest, e := chat.AnswerDigest(a.data, prev.Session, job, prev.Input, prev.Step, nil)
			return e == nil && model.ConfirmAnswerLocked(a.data, job, prev.Job.Approval, prev.Result, digest)
		}
	}
	step := r.Step
	if policy.DictionaryTools(r.IntentTemplate) {
		step = r.IntentTemplate
	}
	return chat.AnswerDigest(a.data, r.Session, r.Job.ID, r.Input, step, verify)
}

// 由 model 在提交锁内查重。正式结果和暂存各按原任务核实，不能把等待清理的正文算作可用回答。
func (a *App) responseAvailable(ref model.ResponseRef, out model.Outcome) bool {
	if ref.Step == policy.Ask || ref.Step == policy.Understand {
		r, err := a.readChatJob(ref.Job)
		if err != nil || r.Step != ref.Step || r.Job.Approval != ref.Approval || r.Result != ref.Result || r.Recipient.Mode != ref.Mode || !r.Recipient.Stages() {
			return false
		}
		s, err := a.policy.StatusLocked()
		if err != nil {
			return false
		}
		active := keepChatStage(r, out, s)
		saved, err := a.chatPublishedLocked(r, out, active)
		return err == nil && (saved || active)
	}
	r, err := a.readModel(ref.Job)
	if err != nil || r.Job.Approval != ref.Approval || r.Result != ref.Result || r.Recipient.Mode != ref.Mode || !r.Recipient.Stages() {
		return false
	}
	s, err := a.policy.StatusLocked()
	if err != nil {
		return false
	}
	if out.Staged && wordDiscardReason(r, out, s, false) == "" {
		return true
	}
	b, err := distill.WordObjectRef(r.wordAttempt(), r.WordRecord)
	return err == nil && b.PublishedObject(a.data, s)
}

// 只在能够核对原任务时补判保存情况，证据缺失交还独立的失权清理。
func (a *App) checkPublication(ref model.ResponseRef, s policy.Status) (int64, error) {
	out, err := model.Lookup(a.data, ref.Job, ref.Approval, ref.Result)
	if err != nil || !out.Staged && !out.NeedsCheck {
		return 0, err
	}
	if ref.Step == policy.Ask || ref.Step == policy.Understand {
		r, e := a.readChatJob(ref.Job)
		if e != nil || r.Step != ref.Step || r.Job.Approval != ref.Approval || r.Result != ref.Result || r.Recipient.Mode != ref.Mode || !r.Recipient.Stages() {
			return 0, ErrStorage
		}
		lost := !keepChatStage(r, out, s)
		saved, e := a.chatPublished(r, out)
		if e != nil {
			// 原任务能证明停止或会话失权时不等消息恢复。不能据缺失推断没有正式回答。
			if lost && out.Staged {
				e = errors.Join(e, model.WithdrawUnverified(a.data, ref.Job, ref.Approval, out))
			}
			return 0, e
		}
		if saved {
			return 0, model.ClearResponse(a.data, ref.Job, ref.Approval, out)
		}
		if lost {
			return 0, model.DiscardChat(a.data, ref.Job, ref.Approval, out)
		}
	} else {
		r, e := a.readModel(ref.Job)
		if e != nil || r.Job.Approval != ref.Approval || r.Result != ref.Result || r.Recipient.Mode != ref.Mode || !r.Recipient.Stages() {
			return 0, ErrStorage
		}
		stage, e := a.reviewWordStage(r, out, s, false)
		if e != nil || stage == wordStageDone {
			return 0, e
		}
		if stage == wordStageUnverified {
			return 0, ErrStorage
		}
	}
	return s.ResponseDeadline(ref.Approval, ref.Job), nil
}
