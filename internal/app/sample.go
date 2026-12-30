package app

import (
	"context"
	"errors"

	"github.com/Yhltmxh/Zhinian/internal/archive"
	"github.com/Yhltmxh/Zhinian/internal/distill"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// SampleQuery 请求一次本机推荐或核对确切的手选版本。不会创建任务、签收输入或授权。
type SampleQuery struct {
	// ExpectedIdentity 绑定看到许可时的本地身份。
	ExpectedIdentity string `json:"expectedIdentity"`
	// ExpectedRevision 同时约束阅读、归属和只归档决定。
	ExpectedRevision uint64 `json:"expectedRevision"`
	// Options 携带选样方式、范围、临时排除和显式选择。
	distill.Options
	// Check 非空时只接受手选清单，重新核对本批摘要，绝不补入其他会话。
	Check string `json:"check"`
}

// RuleView 让用户辨认持久的只归档范围，不返回未获准的会话、项目或领域名。
type RuleView struct {
	// ID 是原决定号，移除只能针对这一个范围。
	ID string `json:"id"`
	// By 是来源、集合、会话、来源项目、本地项目或领域。
	By string `json:"by"`
	// Source 在跨来源的领域规则中为空。
	Source string `json:"source"`
	// Collection 对应限定了集合的拒绝范围。
	Collection string `json:"collection"`
	// Example 指向本次清单中一个可读且精确匹配的版本，可能为空。
	Example string `json:"example"`
	// Matches 只统计本次可读且确认命中的版本，不计归属不明的项。
	Matches int `json:"matches"`
}

// SampleView 是只在当前许可下有效的临时清单，刷新后可用原参数核对。
type SampleView struct {
	// Sample 含已获准版本的分类、选择及本批指纹。
	distill.Sample
	// Rules 为现有拒绝规则，单独管理，不进入许可清单。
	Rules []RuleView `json:"rules"`
	// Locked 统计因未获阅读许可而未进入清单的版本。
	Locked int `json:"locked"`
	// Unavailable 是证据或归属待核对的版本数。
	Unavailable int `json:"unavailable"`
	// Isolated 是任务记录无法核对的数量。
	Isolated int `json:"isolated"`
	// Checked 仅表示用户给出的本地范围摘要与实际版本及步骤一致。
	Checked bool `json:"checked"`
	// 只供原实例核对读取期间的归档变化，不随响应交给页面，也不并入可重查的摘要。
	source        *archive.Archive
	importVersion uint64
}

// CategoryCommand 只修改选定会话的本地归属，两个名称均需明确提供。
type CategoryCommand struct {
	// Decision 约束本次手动操作。
	Decision
	// ID 是用于核对会话和读权的确切版本号。
	ID string `json:"id"`
	// Category 分别指定手动项目和领域，传空串明确撤去对应项。
	archive.Category
}

// RestrictCommand 只接受类别，由后台从已读归档解析真实范围。
type RestrictCommand struct {
	// Decision 绑定当前策略修订和重交键。
	Decision
	// ID 定位原文版本，不能传项目名称或规则指纹。
	ID string `json:"id"`
	// By 选择一种已知的范围。
	By string `json:"by"`
}

// RemoveRuleCommand 单独解除一个持续限制，不创建其他许可。
type RemoveRuleCommand struct {
	// Decision 绑定用户决定时的条件。
	Decision
	// Grant 仅接受仍有效的只归档决定号。
	Grant string `json:"grant"`
}

// Samples 按已完成的归档事实和现有读权建立候选，逐条复核，交付前再次核对修订。
func (a *App) Samples(ctx context.Context, q SampleQuery) (SampleView, error) {
	if err := ctx.Err(); err != nil {
		return SampleView{}, err
	}
	if !digestID.MatchString(q.ExpectedIdentity) || q.Check != "" && (q.Mode != "manual" || !digestID.MatchString(q.Check)) {
		return SampleView{}, ErrInvalid
	}
	status, err := a.policy.Status()
	if err != nil {
		return SampleView{}, permissionError(err)
	}
	if status.Head.Identity != q.ExpectedIdentity || status.Head.Revision != q.ExpectedRevision {
		return SampleView{}, ErrConflict
	}
	// 先记下版本再查签收进度。读取期间不占用应用锁，变化由两次交付复核拦截。
	a.mu.Lock()
	v := SampleView{source: a.archive, importVersion: a.importVersion}
	a.mu.Unlock()
	index, isolated, err := a.archiveIndex(ctx)
	if err != nil {
		return SampleView{}, err
	}
	// 同一会话不同来源项目可能复用完全相同的原话，必须在排序前查全这一组。
	var refs []archive.Ref
	for _, e := range index {
		if status.ChecksProject(e.ref.Source, e.ref.Collection) {
			refs = append(refs, e.ref)
		}
	}
	if len(refs) > 0 {
		status, err = a.archive.ProjectHistory(ctx, status, refs)
		if err != nil {
			return SampleView{}, permissionError(err)
		}
	}
	sampler, err := distill.NewSampler(status, q.Options)
	if err != nil {
		return SampleView{}, ErrInvalid
	}
	v.Isolated = isolated
	for _, r := range status.Restrictions {
		v.Rules = append(v.Rules, RuleView{ID: r.ID, By: r.Rule.By, Source: r.Rule.Source, Collection: r.Rule.Collection})
	}
	for id, e := range index {
		if err := ctx.Err(); err != nil {
			return SampleView{}, err
		}
		if status.ReadGrant(e.ref.Source, e.ref.Collection, e.ref.Scope()) == "" {
			v.Locked++
			continue
		}
		entry, err := a.archive.Grouped(ctx, e.ref, status.Head)
		if errors.Is(err, archive.ErrUnverified) || errors.Is(err, archive.ErrPending) {
			v.Unavailable++
			continue
		}
		if err != nil {
			return SampleView{}, permissionError(err)
		}
		if err := sampler.Add(id, entry); err != nil {
			return SampleView{}, ErrInvalid
		}
		// 只从本次确实可读的版本中找示例。不再可读时仍可用原决定号移除。
		for i, r := range status.Restrictions {
			if match, ok := entry.Group.RuleFor(r.Rule.By); ok && match == r.Rule {
				rv := &v.Rules[i]
				rv.Matches++
				if rv.Example == "" || id < rv.Example {
					rv.Example = id
				}
			}
		}
	}
	v.Sample, err = sampler.Finish()
	if err != nil {
		return SampleView{}, ErrInvalid
	}
	if q.Check != "" {
		if q.Check != v.Digest {
			return SampleView{}, ErrConflict
		}
		v.Checked = true
	}
	if err := a.ConfirmDelivery(ctx, v); err != nil {
		return SampleView{}, err
	}
	return v, nil
}

// 只从应用实际签收的版本派生写入目标。归档材料本身由 archive 再按读权核对。
func (a *App) classificationTarget(ctx context.Context, d Decision, id string) (archiveEntry, error) {
	if !commandKey.MatchString(d.RequestKey) || !digestID.MatchString(d.ExpectedIdentity) || !digestID.MatchString(id) {
		return archiveEntry{}, ErrInvalid
	}
	entries, _, err := a.archiveIndex(ctx)
	if err != nil {
		return archiveEntry{}, err
	}
	e, ok := entries[id]
	if !ok {
		return archiveEntry{}, ErrInvalid
	}
	return e, nil
}

// 调用方持有应用锁。备份安全点内不能改变分类或持久限制。
func (a *App) canClassify() error {
	if a.stopped {
		return ErrStopped
	}
	if a.backup != "" {
		return ErrBackingUp
	}
	return nil
}

func (d Decision) head() policy.Head {
	return policy.Head{Identity: d.ExpectedIdentity, Revision: d.ExpectedRevision}
}

// SetCategory 在一次决定中更新或撤去手动分类。
func (a *App) SetCategory(ctx context.Context, c CategoryCommand) (policy.Receipt, error) {
	e, err := a.classificationTarget(ctx, c.Decision, c.ID)
	if err != nil {
		return policy.Receipt{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.canClassify(); err != nil {
		return policy.Receipt{}, err
	}
	r, err := a.archive.Classify(ctx, e.ref, c.head(), c.RequestKey, c.Category)
	if errors.Is(err, archive.ErrInvalid) {
		return policy.Receipt{}, ErrInvalid
	}
	return r, permissionError(err)
}

// Restrict 以当前版本的真实归属建立只归档规则，不直接使用来自页面的范围。
func (a *App) Restrict(ctx context.Context, c RestrictCommand) (policy.Receipt, error) {
	e, err := a.classificationTarget(ctx, c.Decision, c.ID)
	if err != nil {
		return policy.Receipt{}, err
	}
	cmd := c.command(policy.ArchiveOnly)
	cmd.Source, cmd.Collection = e.ref.Source, e.ref.Collection
	cmd.Records = []string{e.ref.Scope()}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.canClassify(); err != nil {
		return policy.Receipt{}, err
	}
	// 响应丢失时只查原决定。即使项目后来改名，也不能用新的归属再次签发限制。
	current, err := a.policy.Head()
	if err != nil {
		return policy.Receipt{}, permissionError(err)
	}
	if c.head() != current {
		r, err := a.policy.RuleReceipt(ctx, cmd, c.By)
		return r, permissionError(err)
	}
	g, err := a.archive.Grouped(ctx, e.ref, current)
	if err != nil {
		return policy.Receipt{}, permissionError(err)
	}
	rule, ok := g.Group.RuleFor(c.By)
	if !ok {
		return policy.Receipt{}, ErrInvalid
	}
	cmd.Rule = &rule
	r, _, err := a.policy.Decide(ctx, cmd)
	return r, permissionError(err)
}

// RemoveRule 只恢复候选资格，不触发处理或取消其他限制。
func (a *App) RemoveRule(ctx context.Context, c RemoveRuleCommand) (policy.Receipt, error) {
	if !commandKey.MatchString(c.RequestKey) || !digestID.MatchString(c.ExpectedIdentity) || len(c.Grant) != 65 || c.Grant[0] != 'G' || !digestID.MatchString(c.Grant[1:]) {
		return policy.Receipt{}, ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.canClassify(); err != nil {
		return policy.Receipt{}, err
	}
	cmd := c.command(policy.DropRule)
	cmd.Grant = c.Grant
	r, _, err := a.policy.Decide(ctx, cmd)
	return r, permissionError(err)
}
