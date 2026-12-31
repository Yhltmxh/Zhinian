package policy

import "context"

// Staged 只在本次业务续验中使用，不保存正文，不是阅读正式结果的许可。
// 模型入口核过原尝试后给出短期依据。执行者写入前持提交锁复查，不能缓存首次读取结论。
type Staged struct {
	owner                 *Policy
	plan                  ModelPlan
	approval, job, answer string
	// available 由模型入口在锁内核对暂存是否仍在，防止清理后继续使用此前取得的副本。
	available func() bool
}

// BindResponseLocked 只供模型入口在提交锁内移交本次有效暂存。原件需重新固定。
// 不核对当前派发许可，单独撤销派发不能取消用户已批准的本地处理。
func (p *Policy) BindResponseLocked(ctx context.Context, plan ModelPlan, job, approval, answer string, available func() bool) (Staged, error) {
	r := Staged{owner: p, plan: plan, job: job, approval: approval, answer: answer, available: available}
	if err := r.checkLocked(ctx, p); err != nil {
		return Staged{}, err
	}
	return r, nil
}

func (r Staged) checkLocked(ctx context.Context, p *Policy) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p == nil || p != r.owner || r.plan.mode != "isolated" || !versionPattern.MatchString(r.answer) || r.available == nil {
		return ErrDenied
	}
	d, err := p.load()
	if err != nil {
		return err
	}
	status := p.status(d)
	permit, ok := status.responses[r.approval]
	if !ok || permit.job != r.job || !status.CanStage(r.approval, r.plan.Digest()) || !r.plan.Valid(status) || !r.available() {
		return ErrDenied
	}
	now := p.now()
	if !p.observeSimulation(now) || now.Unix() >= permit.expires {
		return ErrDenied
	}
	return ctx.Err()
}

// CheckChatAnswerLocked 在会话保存许可的提交锁内检查本轮关联和原回答摘要。
// 只有旧演示允许用固定回答补齐第二代消息。普通模式没有回答写入入口。
func (p *Policy) CheckChatAnswerLocked(ctx context.Context, r Staged, session, store, job, question, answer string) error {
	if r.owner == nil {
		d, err := p.load()
		if err != nil {
			return err
		}
		status := p.status(d)
		if !status.ChatIn(session, "") || status.ChatStore(session) != store {
			return ErrDenied
		}
		return ctx.Err()
	}
	q := r.plan.dialogue
	if q == nil || q.session != session || q.store != store || q.question != question || r.job != job || r.answer != answer {
		return ErrDenied
	}
	return r.checkLocked(ctx, p)
}
