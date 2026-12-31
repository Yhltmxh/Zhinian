package model

import (
	"context"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func chatCase(t *testing.T, d *local.Data, p *policy.Policy, key string, recipient Recipient) Request {
	t.Helper()
	ctx := t.Context()
	session := strings.Repeat(key, 64)
	issue := func(a policy.Action, k string) string {
		h, _ := p.Head()
		r, _, err := p.Decide(ctx, policy.LocalCommand{ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, RequestKey: strings.Repeat(k, 32), Action: a, Source: "chat", Collection: "offline", Records: []string{session}})
		if err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	x := &policy.Dialogue{Session: session, Version: session, Store: issue(policy.Store, "a"), Read: issue(policy.Read, "b"), Step: policy.Ask, Template: "v1", Messages: []policy.Message{{Role: "system", Content: "指令"}, {Role: "user", Content: "我的问题"}}}
	q := Request{Dialogue: x, Recipient: recipient}
	plan, err := x.Bind(q.Recipient.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	h, _ := p.Head()
	ticket, err := p.PreviewChat(ctx, h, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	k := strings.Repeat(key, 32)
	r, _, err := p.ApproveOffline(ctx, policy.LocalCommand{ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, Action: policy.Offline, RequestKey: k}, plan, plan.Digest(), ticket)
	if err != nil {
		t.Fatal(err)
	}
	q.Approval, q.Job = r.ID, policy.OfflineJob(h.Identity, k)
	return q
}

func TestCallChatDoesNotBorrowWordApprovalOrHistory(t *testing.T) {
	ctx := t.Context()
	d := open(t, t.TempDir())
	p, words := offlineCase(t, d)
	q := chatCase(t, d, p, "7", words.Recipient)
	var calls int
	var send Transfer = func(r Recipient, b string, late func(string) error) func(context.Context) Reply {
		calls++
		if strings.Contains(b, q.Dialogue.Session) || !strings.Contains(b, "我的问题") || strings.Contains(b, "PostgreSQL") {
			t.Fatal("请求范围错误")
		}
		return Fixed("离线回答")(r, b, late)
	}
	wrong := q
	wrong.Approval = words.Approval
	if _, err := Call(ctx, d, p, wrong, send); err == nil {
		t.Error("批准串用")
	}
	wrong = q
	wrong.Fields = words.Fields
	if _, err := Call(ctx, d, p, wrong, send); err == nil {
		t.Error("混合用途")
	}
	q.Dialogue.Messages[1].Content += "夹带上文"
	if _, err := Call(ctx, d, p, q, send); err == nil || calls != 0 {
		t.Fatal("预览后改动仍可派发")
	}
	q.Dialogue.Messages[1].Content = "我的问题"
	w, err := Call(ctx, d, p, q, send)
	if err != nil {
		t.Fatal(err)
	}
	o, err := w(ctx)
	if err != nil || !o.Matches("离线回答") || calls != 1 {
		t.Fatal("仅一次完整交接", err)
	}
	w, err = Call(ctx, d, p, words, Fixed("[]"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w(ctx); err != nil {
		t.Fatal(err)
	}
	usage, err := UsageReport(ctx, d)
	if err != nil || usage.All.Count != 2 || usage.ForStep(policy.Ask).All.Count != 1 || usage.ForStep("dictionary.suggest").All.Count != 1 {
		t.Fatal("按用途分列后合计不得重复", err)
	}
}

func TestCallRefusesWrongProfileAndCapacityBeforeAttempt(t *testing.T) {
	for _, override := range []bool{true, false} {
		d := open(t, t.TempDir())
		p := policy.New(d)
		r := Recipient{Profile: sampleProfile(), Revision: 1, Override: override}
		if !override {
			r.Profile.ContextTokens, r.Profile.OutputTokens = 2, 1
		}
		q := chatCase(t, d, p, "7", r)
		if _, err := Call(t.Context(), d, p, q, Fixed("收到")); err == nil {
			t.Error("问答只能在全局接收方的容量内派发")
		}
		report, err := UsageReport(t.Context(), d)
		if err != nil || len(report.Tasks) != 0 {
			t.Error("不合格的接收方不得登记尝试")
		}
	}
}

// 用同一个模型和同一句输入调换批准，必须在传输接管前拒绝。
func TestCallThreeSeparatePurposes(t *testing.T) {
	d := open(t, t.TempDir())
	ctx := t.Context()
	p, words := offlineCase(t, d)
	ask := chatCase(t, d, p, "7", words.Recipient)
	intent := ask
	x := *ask.Dialogue
	x.Step, x.Template = policy.Understand, "intent-v1"
	intent.Dialogue = &x
	plan, err := x.Bind(intent.Recipient.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	h, _ := p.Head()
	seal, err := p.PreviewChat(ctx, h, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("8", 32)
	grant, _, err := p.ApproveOffline(ctx, policy.LocalCommand{Action: policy.Offline, ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, RequestKey: key}, plan, plan.Digest(), seal)
	if err != nil {
		t.Fatal(err)
	}
	intent.Approval, intent.Job = grant.ID, policy.OfflineJob(h.Identity, key)
	var n int
	var send Transfer = func(r Recipient, b string, f func(string) error) func(context.Context) Reply {
		n++
		return Fixed("合成回执")(r, b, f)
	}
	all := []Request{ask, intent, words}
	for i, q := range all {
		for j, other := range all {
			if i == j {
				continue
			}
			swapped := q
			swapped.Job, swapped.Approval = other.Job, other.Approval
			if _, err := Call(ctx, d, p, swapped, send); err == nil || n != 0 {
				t.Fatal("跨用途冒用批准", i, j)
			}
		}
	}
	x.History = []string{ask.Job}
	if _, err := Call(ctx, d, p, intent, send); err == nil || n != 0 {
		t.Fatal("意图不得附带上文")
	}
	x.History = nil
	for _, q := range all {
		wait, err := Call(ctx, d, p, q, send)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := wait(ctx); err != nil {
			t.Fatal(err)
		}
	}
	report, err := UsageReport(ctx, d)
	if err != nil || n != 3 || report.All.Count != 3 || report.ForStep(policy.Ask).All.Count != 1 || report.ForStep(policy.Understand).All.Count != 1 || report.ForStep("dictionary.suggest").All.Count != 1 {
		t.Fatal("三种用途统计串用", err)
	}
}
