package policy

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func testGroup() Group {
	return Group{Source: "chatgpt", Collection: "set-1", Conversation: "C" + sample, Project: variant, Manual: sample, Domain: variant}
}

func TestRulesUseVerifiedKeysAndUnknownGroupsStayLocal(t *testing.T) {
	matched := testGroup()
	for _, by := range []string{"source", "collection", "conversation", "project", "manual", "domain"} {
		t.Run(by, func(t *testing.T) {
			rule, ok := matched.RuleFor(by)
			if !ok {
				t.Fatal("可核实归属未给出规则")
			}
			s := Status{Restrictions: []Restriction{{ID: "G" + variant, Rule: rule}}}
			if s.Exclusion(matched) != "only" {
				t.Fatal("同一类别可被选中")
			}
			other := matched
			other.Conversation = "C" + variant
			if (s.Exclusion(other) == "only") != (by != "conversation") {
				t.Fatal("同类新会话或会话级范围错误")
			}
			other.Collection = "set-2"
			if (s.Exclusion(other) == "only") != (by == "source" || by == "domain") {
				t.Fatal("规则误跨集合")
			}
			other.Domain = ""
			other.Project = ""
			if by == "project" && s.Exclusion(other) != "" {
				t.Fatal("无关集合被牵连")
			}
			other.Collection = matched.Collection
			if (by == "project" || by == "domain") && s.Exclusion(other) != "unknown" {
				t.Fatal("未知归属放行")
			}
			other.Source = "example"
			other.Collection = "sample"
			other.Domain = variant
			if (s.Exclusion(other) == "only") != (by == "domain") {
				t.Fatal("跨来源匹配错误")
			}
			if by == "project" {
				x := matched
				x.Manual = variant
				if s.Exclusion(x) != "only" {
					t.Fatal("手动分类绕过来源限制")
				}
				x.Project = sample
				if s.Exclusion(x) != "" {
					t.Fatal("把本地同名项目误判为来源项目")
				}
			}
		})
	}
	for _, by := range []string{"", "xxx", "domain", "manual", "project", "conversation"} {
		if _, ok := (Group{Source: "example", Collection: "sample"}).RuleFor(by); ok {
			t.Fatal("可猜测未知范围")
		}
	}
}

func TestRulesPersistWithoutBecomingGrants(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	p := accessPolicy(t, dir)
	read := decision(Read, 0, '1')
	read.Source, read.Collection = "chatgpt", "set-1"
	rule := Rule{By: "project", Source: read.Source, Collection: read.Collection, Key: variant}
	c := read
	c.Action = ArchiveOnly
	c.Rule = &rule
	c.ExpectedIdentity = identity(t, p)
	if _, _, err := p.Decide(ctx, c); !errors.Is(err, ErrDenied) {
		t.Fatal("未读版本设规则", err)
	}
	r := approve(t, p, read)
	c.ExpectedRevision = 1
	c.RequestKey = strings.Repeat("2", 32)
	for _, change := range []func(*LocalCommand){
		func(c *LocalCommand) { c.Rule = nil }, func(c *LocalCommand) { c.Rule.Key = "" }, func(c *LocalCommand) { c.Rule.Collection = "set-2" },
		func(c *LocalCommand) { c.Action = Store }, func(c *LocalCommand) { c.Rule.By = "send" }, func(c *LocalCommand) { c.Records = []string{variant} },
		func(c *LocalCommand) { c.Grant = r.ID }, func(c *LocalCommand) { c.Rule.By = "source" },
	} {
		x, v := c, rule
		x.Rule = &v
		change(&x)
		if _, _, err := p.Decide(ctx, x); !errors.Is(err, ErrDenied) {
			t.Fatal("不合规的限制范围被接受", err)
		}
	}
	a := approve(t, p, c)
	if again, fresh, err := p.Decide(ctx, c); err != nil || fresh || again != a {
		t.Fatal("规则重复落盘", err)
	}
	altered := c
	altered.ExpectedRevision = 2
	altered.RequestKey = strings.Repeat("3", 32)
	if _, _, err := p.Decide(ctx, altered); !errors.Is(err, ErrConflict) {
		t.Fatal("同范围重复启用", err)
	}
	p = New(p.data)
	s, err := p.Status()
	if err != nil || len(s.Grants) != 1 || len(s.Restrictions) != 1 || s.Restrictions[0].ID != a.ID || s.Exclusion(testGroup()) != "only" {
		t.Fatal("重建丢失规则或混入许可", err)
	}
	allowed(t, p, Access{Action: Read, Source: read.Source, Collection: read.Collection, Record: sample}, true)
	allowed(t, p, Access{Action: ArchiveOnly, Source: read.Source, Collection: read.Collection, Record: sample, Grant: a.ID}, false)
	drop := LocalCommand{ExpectedIdentity: s.Head.Identity, ExpectedRevision: s.Head.Revision, Action: Revoke, RequestKey: strings.Repeat("4", 32), Grant: a.ID}
	if _, _, err := p.Decide(ctx, drop); !errors.Is(err, ErrDenied) {
		t.Fatal("普通撤销偷偷移除规则", err)
	}
	drop.Action = DropRule
	drop.Grant = r.ID
	if _, _, err := p.Decide(ctx, drop); !errors.Is(err, ErrDenied) {
		t.Fatal("移除规则撤掉阅读", err)
	}
	drop.Grant = a.ID
	approve(t, p, drop)
	s, err = p.Status()
	if err != nil || len(s.Restrictions) != 0 || len(s.Grants) != 1 || s.Exclusion(testGroup()) != "" || s.Head.Revision != 3 {
		t.Fatal("规则移除影响了其他授权", err)
	}
	if receipt, fresh, err := p.Decide(ctx, c); err != nil || fresh || !receipt.Revoked {
		t.Fatal("旧决定重交恢复了规则", err)
	}
	c.RequestKey = strings.Repeat("5", 32)
	c.ExpectedRevision = 3
	approve(t, p, c)
	root := strings.Repeat("d", 64)
	approve(t, p, LocalCommand{Action: Read, ExpectedRevision: 4, RequestKey: strings.Repeat("6", 32), Source: "markdown", Collection: "vault", Records: []string{root}})
	scope := BackupScope{Target: variant, Vault: root, History: true}
	backup := LocalCommand{Action: Backup, ExpectedRevision: 5, RequestKey: strings.Repeat("7", 32), Backup: &scope}
	signed := approve(t, p, backup)
	data, err := p.BackupHistory(ctx, BackupPermit{Scope: scope, Grant: signed.ID, RequestKey: backup.RequestKey})
	if err != nil || !bytes.Contains(data, []byte(`"by":"project"`)) || bytes.Contains(data, []byte(c.RequestKey)) {
		t.Fatal("拒绝规则未进入历史或夹带命令键", err)
	}
}
