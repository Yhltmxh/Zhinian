package policy

import "context"

// Offline 只准本次任务按核准用途使用单次离线传输替身。它不能授予真实外发权。
const Offline Action = "offline"

// Outbound 只在确认平台计费后允许本次正式派发。
const Outbound Action = "outbound"

func (a Action) dispatch() bool  { return a == Offline || a == Outbound }
func (p ModelPlan) stages() bool { return p.mode == "isolated" || p.mode == "live" }

const wordStep = "dictionary.suggest"

// OfflineJob 用原策略身份和原命令键定位任务，不能据此推断已批准。
func OfflineJob(identity, key string) string {
	if !versionPattern.MatchString(identity) || !keyPattern.MatchString(key) {
		return ""
	}
	return sum([]byte("dictionary-offline-v1\x00" + identity + "\x00" + key))
}

// TransferPermit 由策略从已批准记录重建，只能在持锁期间用于核对实际请求。
type TransferPermit struct {
	action Action
	// Approval 是可单独撤销的决定号。
	Approval string
	// Job 只与一次用户提交对应。
	Job string
	// Step 固定允许的业务步骤。
	Step string
	// Scope 含模板、使用顺序、来源与具体接收方。
	Scope string
	// Recipient 固定选项和本次设置修订。
	Recipient string
	// Retry 绑定本批已另行确认的失败或结果无法取回的证据。空值不能用于重试。
	Retry   string
	expires int64
	current func() bool
}

// Current 只在持有原提交锁时调用。核账可能耗时，移交前再核截止时间及当前原件。
func (p TransferPermit) Current() bool { return p.current != nil && p.current() }

// ApproveOffline 只接受本批预览明确提交的离线派发决定。重交核账不续期。
func (p *Policy) ApproveOffline(ctx context.Context, c LocalCommand, plan ModelPlan, scope string, ticket PreviewSeal) (Receipt, bool, error) {
	if plan.mode != "" || c.Action != Offline || (plan.dialogue == nil && plan.step != wordStep) {
		return Receipt{}, false, ErrDenied
	}
	return p.approvePlan(ctx, c, plan, scope, ticket)
}

// ApproveIsolated 仅在分别同意单次本机派发与响应暂存后核准当前预览。
func (p *Policy) ApproveIsolated(ctx context.Context, c LocalCommand, plan ModelPlan, scope string, ticket PreviewSeal, stage bool) (Receipt, bool, error) {
	if !stage || plan.mode != "isolated" || c.Action != Offline || plan.dialogue == nil && plan.step != wordStep {
		return Receipt{}, false, ErrDenied
	}
	return p.approvePlan(ctx, c, plan, scope, ticket)
}

// ApproveLive 分别核对本次正式外发、平台计费和临时保存的决定，重交原命令不续期。
func (p *Policy) ApproveLive(ctx context.Context, c LocalCommand, plan ModelPlan, scope string, ticket PreviewSeal, stage, charge bool) (Receipt, bool, error) {
	if !stage || !charge || plan.mode != "live" || c.Action != Outbound || plan.dialogue == nil && plan.step != wordStep {
		return Receipt{}, false, ErrDenied
	}
	return p.approvePlan(ctx, c, plan, scope, ticket)
}

// ResponseGrant 由原派发决定定位独立可撤销的临时许可，不代表该许可已签发。
func ResponseGrant(approval string) string { return "G" + sum([]byte("response-v1\x00"+approval)) }

// AcquireOffline 与撤销共用提交锁。持锁者仅可复核并同步移交一次不可变请求，等待前须释放。
// 重启、到期、原件变化或撤权后均不能取得旧许可。
func (p *Policy) AcquireOffline(ctx context.Context, grant string, plan ModelPlan) (TransferPermit, func(), error) {
	if plan.mode == "live" {
		return TransferPermit{}, nil, ErrDenied
	}
	return p.AcquireTransfer(ctx, grant, plan)
}

// AcquireTransfer 按实际模式核对单次许可。持锁交接后必须先释放再等待网络。
// 正式派发另核 Outbound 动作，不因请求字节一致或服务名称相同而沿用离线许可。
func (p *Policy) AcquireTransfer(ctx context.Context, grant string, plan ModelPlan) (TransferPermit, func(), error) {
	p.mu.Lock()
	permit, err := p.transferPermit(ctx, grant, plan)
	if err != nil {
		p.mu.Unlock()
		return TransferPermit{}, nil, err
	}
	permit.current = func() bool {
		if !plan.current() {
			return false
		}
		now := p.now()
		return p.observeSimulation(now) && now.Unix() < permit.expires
	}
	return permit, p.mu.Unlock, nil
}

func (p *Policy) transferPermit(ctx context.Context, grant string, plan ModelPlan) (TransferPermit, error) {
	if err := ctx.Err(); err != nil {
		return TransferPermit{}, err
	}
	d, err := p.load()
	if err != nil {
		return TransferPermit{}, err
	}
	status := p.status(d)
	permit, ok := status.transfers[grant]
	if !ok || (permit.action == Outbound) != (plan.mode == "live") || permit.Step != plan.step || permit.Scope != plan.Digest() || !plan.Valid(status) || plan.mode == "local" || plan.stages() && !status.CanStage(grant, plan.Digest()) {
		return TransferPermit{}, ErrDenied
	}
	now := p.now()
	if !p.observeSimulation(now) || now.Unix() >= permit.expires {
		return TransferPermit{}, ErrDenied
	}
	return permit, ctx.Err()
}

type responseScope struct {
	job     string
	digest  string
	expires int64
}

// CanStage 只供查询和清理时核对同次批准的范围与期限。实际使用仍须锁内核对原读权。
func (s Status) CanStage(approval, scope string) bool {
	return scope != "" && s.responses[approval].digest == scope
}

// AcquireResponse 在协议回执落盘前复核原来的会话保存和阅读或字段用途许可。
// 成功后在释放提交锁前调用第一个函数检查时限和取消，再在完成提交后立即调用第二个函数释放锁。
// 接管后只撤销派发不追溯已发请求。此时已释放笔记原件，业务续验时还须重新固定来源。
func (p *Policy) AcquireResponse(ctx context.Context, approval string, plan ModelPlan) (func() bool, func(), error) {
	p.mu.Lock()
	if err := ctx.Err(); err != nil {
		p.mu.Unlock()
		return nil, nil, err
	}
	d, err := p.load()
	if err != nil {
		p.mu.Unlock()
		return nil, nil, err
	}
	status := p.status(d)
	if !plan.canUse(status) || plan.mode == "local" || plan.stages() && !status.CanStage(approval, plan.Digest()) {
		p.mu.Unlock()
		return nil, nil, ErrDenied
	}
	current := func() bool {
		if ctx.Err() != nil {
			return false
		}
		if plan.mode == "" {
			return true
		}
		now := p.now()
		return p.observeSimulation(now) && now.Unix() < status.responses[approval].expires
	}
	return current, p.mu.Unlock, nil
}
