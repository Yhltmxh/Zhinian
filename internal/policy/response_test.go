package policy

import (
	"strings"
	"testing"
	"time"
)

func TestResponseGrantIndependent(t *testing.T) {
	for _, stop := range []string{"dispatch", "stage", "source", "expiry"} {
		t.Run(stop, func(t *testing.T) {
			p, base, c := simulationFixture(t)
			ctx := t.Context()
			original, err := base.note.Bind([]Fragment{{Ref: "s1", Field: "title", Text: "测试"}}, FixedWordTemplate("词典", wordStep, "2", "JSON"), variant)
			if err != nil {
				t.Fatal(err)
			}
			plan := original.Completion("isolated", sample)
			ticket := issuePreview(t, p, plan, "")
			c.Action = Offline
			if _, _, err = p.ApproveOffline(ctx, c, plan, plan.Digest(), ticket); err == nil {
				t.Fatal("没有暂存授权也签发了单次传输")
			}
			if _, _, err = p.ApproveIsolated(ctx, c, plan, plan.Digest(), ticket, false); err == nil {
				t.Fatal("未同意暂存")
			}
			if _, _, err = p.ApproveIsolated(ctx, c, original, original.Digest(), ticket, true); err == nil {
				t.Fatal("混用原固定样本")
			}
			receipt, fresh, err := p.ApproveIsolated(ctx, c, plan, plan.Digest(), ticket, true)
			if err != nil || !fresh {
				t.Fatal("不能分别授权", err)
			}
			stage := ResponseGrant(receipt.ID)
			check := func(current *Policy, dispatch, response bool) {
				t.Helper()
				_, release, e := current.AcquireOffline(ctx, receipt.ID, plan)
				if e == nil {
					release()
				}
				if (e == nil) != dispatch {
					t.Fatal("错误的发送许可", e)
				}
				_, release, e = current.AcquireResponse(ctx, receipt.ID, plan)
				if e == nil {
					release()
				}
				if (e == nil) != response {
					t.Fatal("错误的暂存许可", e)
				}
				if _, release, e = current.AcquireResponse(ctx, stage, plan); e == nil {
					release()
					t.Fatal("能用错配的派发编号取回暂存")
				}
			}
			check(p, true, true)
			// 重启不允许重发，仍能在原期限内按许可处理已收到的完整结果。
			check(New(p.data), false, true)
			if stop == "expiry" {
				now, release, e := p.AcquireResponse(ctx, receipt.ID, plan)
				if e != nil || !now() {
					t.Fatal("尚未到期", e)
				}
				p.now = func() time.Time { return time.Unix(ticket.Expires, 0) }
				valid := now()
				release()
				if valid {
					t.Fatal("重读尝试期间许可到期仍可提交正文")
				}
				check(p, false, false)
				return
			}
			g := map[string]string{"dispatch": receipt.ID, "stage": stage, "source": base.note.parts[0].read.Grant}[stop]
			revoke := approve(t, p, LocalCommand{Action: Revoke, Grant: g, ExpectedRevision: 3, RequestKey: strings.Repeat("4", 32)})
			check(p, false, stop == "dispatch")
			check(New(p.data), false, stop == "dispatch")
			if stop == "stage" {
				checkIMEBackup(t, p, 4, receipt.ID, stage, revoke.ID, ticket.Seal, "ime-model", "model-response")
			}
		})
	}
}
