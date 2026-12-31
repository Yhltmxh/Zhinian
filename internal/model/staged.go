package model

import (
	"context"
	"slices"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// MayKeep 只供后台清理前按当前状态检查原暂存是否仍在期限内，不授予正文读取。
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

// ReadResponse 只供业务模块在原任务内续验隔离回答。重建时用原接收方、原许可和重新核过的业务输入。
// 过期、撤权、清理中或正文已撤下时不返回任何内容。不能用重启后的设置或固定样本代替。
func ReadResponse(ctx context.Context, d *local.Data, p *policy.Policy, q Request) (string, policy.Staged, error) {
	if !p.BoundTo(d) || q.Recipient.Mode != "isolated" || !digestPattern.MatchString(q.Job) {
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
	if a.State != received || a.Removal != "" || a.Response == "" || c.Mode != "isolated" || c.Job != q.Job || c.Approval != q.Approval || c.Scope != plan.Digest() || c.Step != plan.Step() || c.Result != key || c.Recipient != q.Recipient.Fingerprint() || c.Model != q.Recipient.Profile.Name || c.Request != hashBytes([]byte(body)) || !slices.Equal(c.Evidence, plan.Evidence()) {
		return "", policy.Staged{}, ErrConflict
	}
	// 只捕获原尝试的摘要和编号，不能让回调在正文撤下后仍持有旧响应。
	fingerprint := a.Answer
	available := func() bool {
		stored, e := readAttempt(d, id)
		return e == nil && stored.State == received && stored.Removal == "" && stored.Answer == fingerprint && stored.Intent.same(c)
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
