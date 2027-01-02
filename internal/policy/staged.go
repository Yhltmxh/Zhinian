package policy

import "context"

// Staged 只在本次业务续验中使用，不保存正文，不是阅读正式结果的许可。
// 模型入口核过原尝试后给出短期依据。执行者写入前持提交锁复查，不能缓存首次读取结论。
type Staged struct {
	owner                         *Policy
	plan                          ModelPlan
	approval, job, answer, result string
	// available 由模型入口在锁内核对暂存是否仍在，防止清理后继续使用此前取得的副本。
	available func() bool
}

// Step 返回原暂存清单中的用途。只供结果所有者选择校验规则，不代替提交前复核。
func (r Staged) Step() string { return r.plan.Step() }

// ToolTemplate 只返回本轮批准过的工具模板。普通文本和手动预览都返回空值。
func (r Staged) ToolTemplate() string {
	if r.plan.dialogue != nil {
		return r.plan.dialogue.tools
	}
	return ""
}

// BindResponseLocked 只供模型入口在提交锁内移交本次有效暂存。原件需重新固定。
// 不核对当前派发许可，单独撤销派发不能取消用户已批准的本地处理。
func (p *Policy) BindResponseLocked(ctx context.Context, plan ModelPlan, job, approval, answer, result string, available func() bool) (Staged, error) {
	r := Staged{owner: p, plan: plan, job: job, approval: approval, answer: answer, result: result, available: available}
	if err := r.checkLocked(ctx, p); err != nil {
		return Staged{}, err
	}
	return r, nil
}

func (r Staged) checkLocked(ctx context.Context, p *Policy) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p == nil || p != r.owner || !r.plan.stages() || !versionPattern.MatchString(r.answer) || !versionPattern.MatchString(r.result) || r.available == nil {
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
// 只有固定演示允许补入样本。仅预览的会话不可写入回答，正式与隔离传输都须复核原暂存。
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

// WordOrigin 在一次词条核对期间绑定实际输入，不保留原文。
type WordOrigin struct {
	field, text, version string
}

// Origin 按清单的口径计算本次词条核对实际使用的字段摘要。
func Origin(field, text, version string) WordOrigin {
	return WordOrigin{field: field, text: sum([]byte(text)), version: version}
}

// CheckWordAnswerLocked 在词条正式保存许可的提交锁内核对正式或试用来源、原任务、查重键、全部字段与暂存。
// 原件仍须由调用方持有。改动其中任意一个输入都不能沿用旧的回答。
func (p *Policy) CheckWordAnswerLocked(ctx context.Context, r Staged, job, result, answer string, origins []WordOrigin, live bool) error {
	if live != (r.plan.mode == "live") || r.plan.step != wordStep || r.plan.dialogue != nil || r.job != job || r.result != result || r.answer != answer || len(r.plan.note.parts) != len(origins) {
		return ErrDenied
	}
	for i, part := range r.plan.note.parts {
		if origins[i] != (WordOrigin{field: part.read.Collection, text: part.text, version: part.version}) {
			return ErrDenied
		}
	}
	return r.checkLocked(ctx, p)
}

// CheckResponseExpiredLocked 只供清理者持原实例提交锁核实暂存已失权。
// 对应批准仍有有效暂存许可或不能核对权限记录时，均不得据此清理。
func (p *Policy) CheckResponseExpiredLocked(approval string) error {
	d, err := p.load()
	if err != nil {
		return err
	}
	if _, active := p.status(d).responses[approval]; approval == "" || active {
		return ErrDenied
	}
	return nil
}

// ResponseDeadline 只向原任务说明当前暂存许可的截止秒数，零表示没有对应许可。
// 判断正文可用性仍须 AcquireResponse，并核实原尝试没有进入清理。
func (s Status) ResponseDeadline(approval, job string) int64 {
	if r, ok := s.responses[approval]; ok && r.job == job {
		return r.expires
	}
	return 0
}

// HasRead 仅供查重与清理暂存时检测原阅读决定已失效，不能据此访问任何记录。
// 词条选材用的主库读权和字段用途各只覆盖一项，换授后不能用新许可代替。
func (s Status) HasRead(grant string) bool {
	for _, id := range s.reads {
		if id == grant && grant != "" {
			return true
		}
	}
	return false
}
