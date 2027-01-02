package policy

import (
	"strings"
	"testing"
)

// 固定相同正文与接收方摘要，单独改变协议模式、计费同意与暂存决定。
func TestLiveRequiresSeparateApproval(t *testing.T) {
	p, base, c := simulationFixture(t)
	plan, err := base.note.Bind([]Fragment{{Ref: "s1", Field: "title", Text: "测试"}}, FixedWordTemplate("词典", wordStep, "2", "指令"), variant)
	if err != nil {
		t.Fatal(err)
	}
	live, trial := plan.Completion("live", sample), plan.Completion("isolated", sample)
	if live.Digest() == "" || live.Digest() == trial.Digest() {
		t.Fatal("正式模式没有独立的批准清单")
	}
	ctx := t.Context()
	ticket := issuePreview(t, p, live, "")
	c.Action = Outbound
	if _, _, e := p.Decide(ctx, c); e == nil {
		t.Fatal("普通本机决定授予外发")
	}
	for _, bad := range []struct {
		plan          ModelPlan
		stage, charge bool
	}{{trial, true, true}, {live, false, true}, {live, true, false}, {live, false, false}} {
		if _, _, e := p.ApproveLive(ctx, c, bad.plan, live.Digest(), ticket, bad.stage, bad.charge); e == nil {
			t.Fatal("离线模式或缺少决定时批准了外发")
		}
	}
	off := c
	off.Action = Offline
	if _, _, e := p.ApproveLive(ctx, off, live, live.Digest(), ticket, true, true); e == nil {
		t.Fatal("离线动作用于正式外发")
	}
	if _, _, e := p.ApproveIsolated(ctx, off, live, live.Digest(), ticket, true); e == nil {
		t.Fatal("借用正式预览批准本机派发")
	}
	if _, _, e := p.ApproveLive(ctx, c, live, live.Digest(), issuePreview(t, p, trial, ""), true, true); e == nil {
		t.Fatal("借用本机预览")
	}
	r, fresh, err := p.ApproveLive(ctx, c, live, live.Digest(), ticket, true, true)
	if err != nil || !fresh {
		t.Fatal("未按原范围授予正式发送与暂存", err)
	}
	deny := func(owner *Policy, plan ModelPlan) {
		t.Helper()
		if _, release, e := owner.AcquireTransfer(ctx, r.ID, plan); e == nil {
			release()
			t.Fatal("已失效的决定或错误模式仍可传输")
		}
	}
	deny(p, trial)
	deny(New(p.data), live)
	if _, release, e := p.AcquireOffline(ctx, r.ID, live); e == nil {
		release()
		t.Fatal("旧接口取得真实批准")
	}
	g, release, err := p.AcquireTransfer(ctx, r.ID, live)
	if err != nil {
		t.Fatal(err)
	}
	ok := g.Current()
	release()
	if !ok || g.Step != wordStep || g.Scope != live.Digest() {
		t.Fatal("批准范围不符")
	}
	status, err := p.Status()
	if err != nil || !status.CanStage(r.ID, live.Digest()) || status.Grants[0].Action != Store || status.Grants[1].Action != Outbound {
		t.Fatal("缺少独立可撤的正式许可", err)
	}
	revoked := approve(t, p, LocalCommand{Action: Revoke, Grant: r.ID, ExpectedRevision: 3, RequestKey: strings.Repeat("5", 32)})
	deny(p, live)
	_, release, err = p.AcquireResponse(ctx, r.ID, live)
	if err != nil {
		t.Fatal("仅撤外发不应撤回恢复权", err)
	}
	release()
	approve(t, p, LocalCommand{Action: Revoke, Grant: ResponseGrant(r.ID), ExpectedRevision: 4, RequestKey: strings.Repeat("6", 32)})
	if _, release, e := p.AcquireResponse(ctx, r.ID, live); e == nil {
		release()
		t.Fatal("撤销暂存后仍然可存")
	}
	checkIMEBackup(t, p, 5, "ime-model", r.ID, revoked.ID, ticket.Seal)
}
