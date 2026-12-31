package policy

import "context"

// Offline 只准本次任务按核准用途使用单次离线传输替身。它不能授予真实外发权。
const Offline Action = "offline"

const wordStep = "dictionary.suggest"

// OfflineJob 用原策略身份和原命令键定位任务，不能据此推断已批准。
func OfflineJob(identity, key string) string {
	if !versionPattern.MatchString(identity) || !keyPattern.MatchString(key) {
		return ""
	}
	return sum([]byte("dictionary-offline-v1\x00" + identity + "\x00" + key))
}

// OfflinePermit 由策略从已批准记录重建，只能在持锁期间用于核对实际请求。
type OfflinePermit struct {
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
	// Retry 是本批用户另外核对过的旧失败依据，空值只允许没有旧失败的任务。
	Retry   string
	expires int64
	current func() bool
}

// Current 只在持有原提交锁时调用。核账可能耗时，移交前再核截止时间及当前原件。
func (p OfflinePermit) Current() bool { return p.current != nil && p.current() }

// ApproveOffline 只接受本批预览明确提交的离线派发决定。重交核账不续期。
func (p *Policy) ApproveOffline(ctx context.Context, c LocalCommand, plan ModelPlan, scope string, ticket PreviewSeal) (Receipt, bool, error) {
	if c.Action != Offline || (plan.dialogue == nil && plan.step != wordStep) {
		return Receipt{}, false, ErrDenied
	}
	return p.approvePlan(ctx, c, plan, scope, ticket)
}

// AcquireOffline 与撤销共用提交锁。持锁者仅可复核并同步移交一次不可变请求，等待前须释放。
// 重启、到期、原件变化或撤权后均不能取得旧许可。
func (p *Policy) AcquireOffline(ctx context.Context, grant string, plan ModelPlan) (OfflinePermit, func(), error) {
	p.mu.Lock()
	permit, err := p.offlinePermit(ctx, grant, plan)
	if err != nil {
		p.mu.Unlock()
		return OfflinePermit{}, nil, err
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

func (p *Policy) offlinePermit(ctx context.Context, grant string, plan ModelPlan) (OfflinePermit, error) {
	if err := ctx.Err(); err != nil {
		return OfflinePermit{}, err
	}
	d, err := p.load()
	if err != nil {
		return OfflinePermit{}, err
	}
	status := p.status(d)
	permit, ok := status.offline[grant]
	if !ok || permit.Step != plan.step || permit.Scope != plan.Digest() || !plan.Valid(status) {
		return OfflinePermit{}, ErrDenied
	}
	now := p.now()
	if !p.observeSimulation(now) || now.Unix() >= permit.expires {
		return OfflinePermit{}, ErrDenied
	}
	return permit, ctx.Err()
}

// AcquireResponse 在隔离回执落盘前复核原来的会话保存和阅读或字段用途许可。
// 接管后只撤销派发不追溯已发请求。此时已释放笔记原件，业务续验时还须重新固定来源。
func (p *Policy) AcquireResponse(ctx context.Context, plan ModelPlan) (func(), error) {
	p.mu.Lock()
	if err := ctx.Err(); err != nil {
		p.mu.Unlock()
		return nil, err
	}
	d, err := p.load()
	if err != nil {
		p.mu.Unlock()
		return nil, err
	}
	if !plan.canUse(p.status(d)) {
		p.mu.Unlock()
		return nil, ErrDenied
	}
	return p.mu.Unlock, nil
}
