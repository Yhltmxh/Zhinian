package app

import (
	"context"
	"errors"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

var errPolicyUnavailable = errors.New("无法核对共享授权记录")

type hold struct {
	// Before 是记录暂停前的任务修订，用于核对合法的历史进度。
	Before uint64 `json:"before"`
	// Reason 仅标记影响整批的共享条件。
	Reason string `json:"reason"`
	// Reconciled 标记暂停中根据既有回执更正前一项的时点，不触发新派发。
	Reconciled uint64 `json:"reconciled,omitzero"`
	// Continue 只在明确发出继续请求后记录。取消不自动改为继续。
	Continue *ResumeCommand `json:"continue,omitzero"`
}

// ResumeCommand 只解除现有任务的暂停状态，不更改当初许可与范围。
type ResumeCommand struct {
	// RequestKey 标识一次明确的继续决定。
	RequestKey string `json:"requestKey"`
	// ExpectedRevision 引用用户看到的暂停修订。
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// Resume 在共享条件恢复且原授权仍有效时让后台继续执行。原命令重交只查当前进度。
func (a *App) Resume(ctx context.Context, id string, c ResumeCommand) (Job, error) {
	if !commandKey.MatchString(c.RequestKey) || c.ExpectedRevision == 0 {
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
	r, j, err := a.load(id)
	if err != nil {
		return Job{}, err
	}
	for _, cancel := range r.Cancellations {
		if c.RequestKey == cancel.RequestKey {
			return Job{}, ErrConflict
		}
	}
	for _, h := range r.Holds {
		if h.Continue != nil && h.Continue.RequestKey == c.RequestKey {
			if *h.Continue != c {
				return Job{}, ErrConflict
			}
			return j, nil
		}
	}
	if a.backup != "" {
		return Job{}, ErrBackingUp
	}
	if r.State != "paused" || j.Revision != c.ExpectedRevision {
		return Job{}, ErrConflict
	}
	b, err := r.batch()
	i := nextItem(r.Items)
	if err != nil || i < 0 || len(r.Holds) == 0 {
		return Job{}, ErrIsolated
	}
	// 解除等待只准使用原决定，不能因为另一批选择了相同会话就改用新权限。
	record := b.Records[i]
	unlock, err := a.policy.Acquire(ctx, policy.Access{Action: policy.Store, Source: record.Ref.Source, Collection: record.Ref.Collection, Record: record.Store, Grant: b.Grant})
	if err != nil {
		return Job{}, permissionError(err)
	}
	defer unlock()
	r.Holds[len(r.Holds)-1].Continue = &c
	r.State = "running"
	return a.enqueueProgress(r, j.Revision)
}
