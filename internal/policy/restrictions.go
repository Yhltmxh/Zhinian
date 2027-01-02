package policy

import "context"

const (
	// ArchiveOnly 拒绝对匹配类别做模型筛选和提炼，不撤销本机阅读。
	ArchiveOnly Action = "archiveOnly"
	// DropRule 只移除一条拒绝规则，不能借普通撤销绕过规则。
	DropRule Action = "dropRule"
)

// Group 来自一份已获准原文和当前手动分类。项目与领域只带不可执行的摘要。
type Group struct {
	// Source 和 Collection 共同区分不同来源的同名项目。
	Source string
	// Collection 是本机稳定的账号集合。
	Collection string
	// Conversation 是跨版本的本机会话身份。
	Conversation string
	// Project 是可核实的来源项目指纹，缺失时为空。
	Project string
	// Manual 是用户指定的本地项目，和来源项目分开。
	Manual string
	// Domain 是用户指定领域的指纹。
	Domain string
}

// Rule 只保存拒绝所需的范围，不复制项目名称、领域名或原话。
type Rule struct {
	// By 可指定来源、集合、会话、来源项目、本地项目或领域。
	By string `json:"by"`
	// Source 在领域规则中留空，领域跨来源生效。
	Source string `json:"source,omitzero"`
	// Collection 约束项目与会话的本地命名空间。
	Collection string `json:"collection,omitzero"`
	// Key 是会话编号或类别指纹，不按名称匹配来源项目。
	Key string `json:"key,omitzero"`
}

// Restriction 关联仍有效的规则和显式移除它所需的决定号。
type Restriction struct {
	// ID 指向一条独立决定。
	ID string
	// Rule 供业务入口核实实际覆盖范围。
	Rule Rule
}

// RuleFor 从实际归属取得规则，绝不从标题猜测未知归属。
func (g Group) RuleFor(by string) (Rule, bool) {
	r := Rule{By: by, Source: g.Source, Collection: g.Collection}
	switch by {
	case "source":
		r.Collection = ""
	case "collection":
	case "conversation":
		r.Key = g.Conversation
	case "project":
		r.Key = g.Project
	case "manual":
		r.Key = g.Manual
	case "domain":
		r.Source, r.Collection, r.Key = "", "", g.Domain
	}
	if !r.valid(g.Source, g.Collection) {
		return Rule{}, false
	}
	return r, true
}

func (r Rule) valid(source, collection string) bool {
	if !KnownSource(source, collection) {
		return false
	}
	switch r.By {
	case "domain":
		return r.Source == "" && r.Collection == "" && versionPattern.MatchString(r.Key)
	case "source":
		return r.Source == source && r.Collection == "" && r.Key == ""
	}
	if r.Source != source || r.Collection != collection {
		return false
	}
	switch r.By {
	case "collection":
		return r.Key == ""
	case "conversation":
		return len(r.Key) == 65 && r.Key[0] == 'C' && versionPattern.MatchString(r.Key[1:])
	case "project", "manual":
		return versionPattern.MatchString(r.Key)
	}
	return false
}

// Exclusion 只决定本地选样应排除的原因。空值绝不意味着已经获准外发。
func (s Status) Exclusion(g Group) string {
	if !KnownSource(g.Source, g.Collection) {
		return "unknown"
	}
	reason := s.projectBlocks[g.Conversation]
	if reason == "only" {
		return reason
	}
	for _, limit := range s.Restrictions {
		r := limit.Rule
		if actual, ok := g.RuleFor(r.By); ok && actual == r {
			return "only"
		}
		// 明确未手动归类就不属于某个本地项目。来源字段不全或领域未知时无法排除命中。
		if r.By == "domain" && g.Domain == "" || r.By == "project" && g.Project == "" && g.Source == r.Source && g.Collection == r.Collection {
			reason = "unknown"
		}
	}
	return reason
}

// 规则的移除和普通撤销分别核对，禁止撤销一次撤销而恢复早先决定。
func (a Action) ends() bool { return a == Revoke || a == DropRule }
func (a Action) canEnd(prior Action) bool {
	switch a {
	case DropRule:
		return prior == ArchiveOnly
	case Revoke:
		return prior == Collect || prior == Read || prior == Store || prior == Backup || prior == Export || prior == Simulate || prior.dispatch()
	}
	return false
}

// RuleReceipt 仅按旧修订核对已经落盘的只归档决定，不从已变化的归属重新推断范围。
// 调用者只给出原版本和类别，当前读权消失也不返回原文或分类。
func (p *Policy) RuleReceipt(ctx context.Context, c LocalCommand, by string) (Receipt, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	d, err := p.load()
	if err != nil {
		return Receipt{}, err
	}
	if c.Action != ArchiveOnly || c.Rule != nil || c.ExpectedRevision >= uint64(len(d.Entries)) {
		return Receipt{}, ErrConflict
	}
	e := d.Entries[c.ExpectedRevision]
	if e.Command.Rule == nil || e.Command.Rule.By != by {
		return Receipt{}, ErrConflict
	}
	c.Rule = e.Command.Rule
	if c.hash() != e.Hash {
		return Receipt{}, ErrConflict
	}
	id := d.grantID(c.RequestKey)
	return Receipt{ID: id, Revision: c.ExpectedRevision + 1, Current: uint64(len(d.Entries)), Revoked: d.revoked(id)}, nil
}

// ChecksProject 指出本次是否须先核实该集合的各版来源项目，手动项目按会话另判。
func (s Status) ChecksProject(source, collection string) bool {
	for _, r := range s.Restrictions {
		if r.Rule.By == "project" && r.Rule.Source == source && r.Rule.Collection == collection {
			return true
		}
	}
	return false
}

// WithProjectHistory 将同一会话的来源项目拒绝合并到本次选样快照，不改存档或许可。
// 看不到某个版本的归属时传空项目，未知不能冲掉其他版本已证实的拒绝。
func (s Status) WithProjectHistory(groups []Group) Status {
	blocks := map[string]string{}
	for _, g := range groups {
		if blocks[g.Conversation] == "only" {
			continue
		}
		for _, r := range s.Restrictions {
			if r.Rule.By != "project" || r.Rule.Source != g.Source || r.Rule.Collection != g.Collection {
				continue
			}
			if g.Project == "" {
				blocks[g.Conversation] = "unknown"
				break
			}
			if r.Rule.Key == g.Project {
				blocks[g.Conversation] = "only"
				break
			}
		}
	}
	s.projectBlocks = blocks
	return s
}
