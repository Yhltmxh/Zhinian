package model

import (
	"context"
	"slices"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// MayKeep 只供查重和清理时按当前状态检查原暂存是否仍在期限内，不授予正文读取。
func (o Outcome) MayKeep(status policy.Status, approval string) bool {
	return o.Staged && status.CanStage(approval, o.scope)
}

// AnswerDigest 只供结果所有者在重开时核对原回执。不能替代阅读许可。
func (o Outcome) AnswerDigest() string {
	if o.State != received {
		return ""
	}
	return o.answer
}

// ReadResponse 只供业务模块在原任务内续验暂存回答。重建时用原接收方、原许可和重新核过的业务输入。
// 过期、撤权、清理中或正文已撤下时不返回任何内容。不能用重启后的设置或固定样本代替。
func ReadResponse(ctx context.Context, d *local.Data, p *policy.Policy, q Request) (string, policy.Staged, error) {
	if !p.BoundTo(d) || !q.Recipient.Stages() || !digestPattern.MatchString(q.Job) {
		return "", policy.Staged{}, ErrInvalid
	}
	plan, body, err := q.freeze()
	if err != nil {
		return "", policy.Staged{}, err
	}
	key, err := q.resultKey(plan, body)
	if err != nil {
		return "", policy.Staged{}, err
	}
	current, release, err := p.AcquireResponse(ctx, q.Approval, plan)
	if err != nil {
		return "", policy.Staged{}, err
	}
	defer release()
	id := attemptID(q.Job)
	a, err := readAttempt(d, id)
	if err != nil {
		return "", policy.Staged{}, err
	}
	c := a.Intent
	if a.State != received || a.Removal != "" || a.Response == "" || c.Mode != q.Recipient.Mode || c.Job != q.Job || c.Approval != q.Approval || c.Scope != plan.Digest() || c.Step != plan.Step() || c.Result != key || c.Recipient != q.Recipient.Fingerprint() || c.Model != q.Recipient.Profile.Name || c.Request != hashBytes([]byte(body)) || !slices.Equal(c.Evidence, plan.Evidence()) {
		return "", policy.Staged{}, ErrConflict
	}
	// 只捕获原尝试的摘要和编号，不能让回调在正文撤下后仍持有旧响应。
	fingerprint, checkTurn := a.Answer, q.CheckTurn
	available := func() bool {
		stored, e := readAttempt(d, id)
		return e == nil && stored.State == received && stored.Removal == "" && stored.Answer == fingerprint && stored.Intent.same(c) && (checkTurn == nil || checkTurn())
	}
	stage, err := p.BindResponseLocked(ctx, plan, c.Job, c.Approval, fingerprint, c.Result, available)
	if err != nil || !current() {
		if err == nil {
			err = policy.ErrDenied
		}
		return "", policy.Staged{}, err
	}
	return a.Response, stage, nil
}

// ResponseRef 只供查重和清理时按原任务检查保留期限和发布状态。没有回答、凭据、发送许可或业务输入。
type ResponseRef struct {
	// Mode 取自原尝试。后台重开清理时必须核对原任务的同一模式。
	Mode string
	// Job 定位签收过的原任务。
	Job string
	// Approval 须匹配本次尝试的原批准。
	Approval string
	// Step 区分问答、理解本句和笔记建议。
	Step string
	// Result 绑定原输入和接收方，避免清除其他回答。
	Result string
	// answer 和 scope 仅供失权时复核原尝试，不授权恢复或读取。
	answer, scope string
}

func (a attempt) responseRef() ResponseRef {
	i := a.Intent
	return ResponseRef{Mode: i.Mode, Job: i.Job, Approval: i.Approval, Step: i.Step, Result: i.Result, answer: a.Answer, scope: i.Scope}
}

// WithdrawExpired 仅在业务证据暂不可核时按原尝试撤下已失权的暂存。
// 不判断业务成功与否，恢复后仍须由原任务核实正式结果。
func (r ResponseRef) WithdrawExpired(d *local.Data, p *policy.Policy) error {
	if !p.BoundTo(d) || r.answer == "" || r.scope == "" {
		return ErrConflict
	}
	lock := d.CommitLock()
	lock.Lock()
	defer lock.Unlock()
	if err := p.CheckResponseExpiredLocked(r.Approval); err != nil {
		return err
	}
	_, err := checkOutcomeLocked(d, r, "withdraw", "")
	return err
}

// PendingResponses 在所有运行模式下逐项核对，已经开始清理的尝试只补无正文的第二代。
// 返回仍有暂存或须补核发布的定位号，不处理发送中或送达不明的尝试。单项异常不挡住其他项清理。
func PendingResponses(ctx context.Context, d *local.Data) ([]ResponseRef, error) {
	ids, err := d.ResponseAttemptIDs()
	if err != nil {
		err = ErrStorage
	}
	var refs []ResponseRef
	for _, id := range ids {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		a, e := readAttempt(d, id)
		if e != nil {
			err = ErrStorage
			continue
		}
		i := a.Intent
		if !stagedMode(i.Mode) {
			continue
		}
		if d.DiscardResponseWrites(id) != nil {
			err = ErrStorage
		}
		if a.Removal == "clearing" {
			if _, e = checkOutcome(d, i.Job, i.Approval, i.Result, "clean", ""); e != nil {
				err = ErrStorage
				continue
			}
		}
		if a.Response != "" || a.NeedsCheck {
			refs = append(refs, a.responseRef())
		}
	}
	return refs, err
}
