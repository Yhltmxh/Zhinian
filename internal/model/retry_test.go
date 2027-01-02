package model

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func nextApproval(t *testing.T, p *policy.Policy, q Request, key string, retry ...string) Request {
	t.Helper()
	h, err := p.Head()
	if err != nil {
		t.Fatal(err)
	}
	plan, err := q.Proof.Bind(q.Fields, q.Template, q.Recipient.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	c := policy.LocalCommand{Action: policy.Offline, RequestKey: strings.Repeat(key, 32), ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision}
	if len(retry) > 0 {
		c.Retry = retry[0]
	}
	ticket, _, err := p.PreviewWords(t.Context(), h, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	receipt, _, err := p.ApproveOffline(t.Context(), c, plan, plan.Digest(), ticket)
	if err != nil {
		t.Fatal(err)
	}
	q.Approval, q.Job = receipt.ID, policy.OfflineJob(h.Identity, c.RequestKey)
	return q
}

func TestNoPreapprovalForRepeat(t *testing.T) {
	for _, finish := range []string{"limit", "refused", "length", "stop"} {
		d := open(t, t.TempDir())
		p, q := offlineCase(t, d)
		other := nextApproval(t, p, q, "5")
		count := 0
		var send Transfer = func(Recipient, string, func(string) error) func(context.Context) Reply {
			count++
			return func(context.Context) Reply { return Reply{Finish: finish, Content: "fixed"} }
		}
		wait, err := Call(t.Context(), d, p, other, send)
		if err != nil {
			t.Fatal(err)
		}
		o, err := wait(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if finish == "stop" {
			if err := Reject(d, other.Job, other.Approval, o.Result); err != nil {
				t.Fatal(err)
			}
		}
		if _, err = Call(t.Context(), d, p, q, send); !errors.Is(err, ErrConflict) || count != 1 {
			t.Errorf("失败前的批准被用来再次派发 %s", finish)
		}
	}
}

func TestReturnPriorAttemptAndApproveRepeat(t *testing.T) {
	d := open(t, t.TempDir())
	p, q := offlineCase(t, d)
	ctx := t.Context()
	var send Transfer = func(Recipient, string, func(string) error) func(context.Context) Reply {
		return func(context.Context) Reply { return Reply{Finish: "stop", Content: "fixed"} }
	}
	wait, err := Call(ctx, d, p, q, send)
	if err != nil {
		t.Fatal(err)
	}
	out, err := wait(ctx)
	if err != nil {
		t.Fatal(err)
	}
	prior, err := q.Previous(ctx, d)
	if err != nil || prior.Job != q.Job || prior.Retry != "" || prior.Pending {
		t.Fatal("未能定位可续验回答", err)
	}
	second := nextApproval(t, p, q, "5")
	var reuse *Reuse
	if _, err := Call(ctx, d, p, second, send); !errors.As(err, &reuse) || reuse.Job != q.Job {
		t.Fatal("没有返回原任务", err)
	}
	if err := Reject(d, q.Job, q.Approval, out.Result); err != nil {
		t.Fatal(err)
	}
	after, err := second.Previous(ctx, d)
	if err != nil || after.Job != "" || !digestPattern.MatchString(after.Retry) {
		t.Fatal("缺少重批核对依据", err)
	}
	third := nextApproval(t, p, q, "6", after.Retry)
	wait, err = Call(ctx, d, p, third, send)
	if err != nil {
		t.Fatal("没有接受失败后另批", err)
	}
	if _, err = wait(ctx); err != nil {
		t.Fatal(err)
	}
	if ids, err := d.SnapshotIDs("attempts"); err != nil || len(ids) != 2 {
		t.Fatal("尝试数量不符")
	}
}
