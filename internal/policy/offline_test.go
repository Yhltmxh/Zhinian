package policy

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestOfflineApprovalBindsJobAndOriginal(t *testing.T) {
	p, plan, c := simulationFixture(t)
	ctx := t.Context()
	ticket := issuePreview(t, p, plan, "")
	demo, _, err := p.ApproveWords(ctx, c, plan, plan.Digest(), ticket)
	if err != nil {
		t.Fatal(err)
	}
	denied := func(p *Policy, grant string, check ModelPlan) {
		t.Helper()
		if _, release, err := p.AcquireOffline(ctx, grant, check); err == nil {
			release()
			t.Fatal("授予错配的模拟派发")
		}
	}
	denied(p, demo.ID, plan)
	plan, err = plan.note.Bind([]Fragment{{Ref: "s1", Field: "title", Text: "测试"}}, FixedWordTemplate("词典", "dictionary.suggest", "1", "指令"), variant)
	if err != nil {
		t.Fatal(err)
	}
	c.Action, c.RequestKey, c.ExpectedRevision = Offline, strings.Repeat("4", 32), 3
	ticket = issuePreview(t, p, plan, "")
	if _, _, err := p.ApproveWords(ctx, c, plan, plan.Digest(), ticket); err != ErrDenied {
		t.Fatal("经演示决定派发", err)
	}
	r, fresh, err := p.ApproveOffline(ctx, c, plan, plan.Digest(), ticket)
	if err != nil || !fresh {
		t.Fatal("不能批准离线派发", err)
	}
	issuePreview(t, p, plan, "")
	permit, release, err := p.AcquireOffline(ctx, r.ID, plan)
	if err != nil {
		t.Fatal(err)
	}
	if !permit.Current() {
		release()
		t.Fatal("交接前复核失败")
	}
	release()
	if permit.Job != OfflineJob(c.ExpectedIdentity, c.RequestKey) || permit.Step != "dictionary.suggest" || permit.Scope != plan.Digest() || permit.Recipient != variant || permit.Approval != r.ID {
		t.Fatal("许可与原决定不符")
	}
	if versions := plan.Evidence(); len(versions) != 1 || versions[0] != variant {
		t.Fatal("未取得重选后稳定的字段版本")
	}
	for _, change := range []func(*ModelPlan){
		func(p *ModelPlan) { p.recipient = sample }, func(p *ModelPlan) { p.template = sample }, func(p *ModelPlan) { p.step = "other" },
	} {
		bad := plan
		change(&bad)
		denied(p, r.ID, bad)
	}
	status, err := p.Status()
	if err != nil || status.Grants[0].ID != r.ID || status.Grants[0].Action != Offline {
		t.Fatal("不能单独撤销派发")
	}
	again := New(p.data)
	denied(again, r.ID, plan)
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, release, err := p.AcquireOffline(stopped, r.ID, plan); !errors.Is(err, context.Canceled) {
		if err == nil {
			release()
		}
		t.Fatal("已取消仍允许接管")
	}
	revoke := approve(t, p, LocalCommand{Action: Revoke, Grant: r.ID, ExpectedRevision: 4, RequestKey: strings.Repeat("5", 32)})
	denied(p, r.ID, plan)
	checkIMEBackup(t, p, 5, "ime-model", r.ID, revoke.ID, ticket.Seal)
}

func TestOfflineExpiryAndFieldRevocation(t *testing.T) {
	for _, expire := range []bool{true, false} {
		p, base, c := simulationFixture(t)
		ctx := t.Context()
		plan, err := base.note.Bind([]Fragment{{Ref: "s1", Field: "title", Text: "测试"}}, FixedWordTemplate("词典", "dictionary.suggest", "1", "指令"), variant)
		if err != nil {
			t.Fatal(err)
		}
		c.Action = Offline
		ticket := issuePreview(t, p, plan, "")
		r, _, err := p.ApproveOffline(ctx, c, plan, plan.Digest(), ticket)
		if err != nil {
			t.Fatal(err)
		}
		if expire {
			permit, release, err := p.AcquireOffline(ctx, r.ID, plan)
			if err != nil {
				t.Fatal(err)
			}
			p.now = func() time.Time { return time.Unix(ticket.Expires, 0) }
			valid := permit.Current()
			release()
			if valid {
				t.Fatal("交接时刻已到期")
			}
		} else {
			approve(t, p, LocalCommand{Action: Revoke, Grant: plan.note.parts[0].read.Grant, ExpectedRevision: 3, RequestKey: strings.Repeat("4", 32)})
		}
		if _, release, err := p.AcquireOffline(ctx, r.ID, plan); err == nil {
			release()
			t.Fatal("到期或撤销用途后仍有派发权")
		}
	}
}

func TestOfflineAndDemonstrationDoNotAlias(t *testing.T) {
	p, base, c := simulationFixture(t)
	ctx := t.Context()
	plan, err := base.note.Bind([]Fragment{{Ref: "s1", Field: "title", Text: "测试"}}, FixedWordTemplate("词典", "dictionary.suggest", "1", "指令"), variant)
	if err != nil {
		t.Fatal(err)
	}
	t1 := issuePreview(t, p, plan, "")
	demo, _, err := p.ApproveWords(ctx, c, plan, plan.Digest(), t1)
	if err != nil {
		t.Fatal(err)
	}
	c.RequestKey, c.Action, c.ExpectedRevision = strings.Repeat("7", 32), Offline, 3
	t2 := issuePreview(t, p, plan, demo.ID)
	r, _, err := p.ApproveOffline(ctx, c, plan, plan.Digest(), t2)
	if err != nil || r.ID == demo.ID {
		t.Fatal("先前的演示决定阻止了独立派发批准", err)
	}
	issuePreview(t, p, plan, demo.ID)
	c = LocalCommand{RequestKey: strings.Repeat("8", 32), Action: Store, ExpectedRevision: 4, ExpectedIdentity: c.ExpectedIdentity, Source: "ime-result", Collection: "offline", WordInput: variant, Records: []string{sample}}
	if _, _, err = p.Decide(ctx, c); err != nil {
		t.Fatal("合格离线结果不能独立确认保存", err)
	}
}
