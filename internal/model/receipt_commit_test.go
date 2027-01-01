package model

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

// 在已封口、尚未替换快照的瞬间跨过截止秒或取消任务。仅靠写前检查会漏掉这段同步时间。
func TestOfficialReceiptCommitExpiry(t *testing.T) {
	for _, mode := range []string{"control", "expiry", "task-cancel", "late"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d, p, q := officialWords(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				plan, body, err := q.freeze()
				if err != nil {
					t.Fatal(err)
				}
				key, err := q.ResultKey()
				if err != nil {
					t.Fatal(err)
				}
				c := intent{Mode: q.Recipient.Mode, Job: q.Job, Step: plan.Step(), Scope: plan.Digest(), Approval: q.Approval, Recipient: q.Recipient.Fingerprint(), Model: q.Recipient.Profile.Name, Service: q.Recipient.service(), Request: hashBytes([]byte(body)), Result: key, Evidence: plan.Evidence()}
				a, fresh, err := q.prepare(ctx, d, c, fixtureGrant(c))
				if err != nil || !fresh {
					t.Fatal("prepare", err)
				}
				a.State = sending
				a, err = updateAttempt(d, a)
				if err != nil {
					t.Fatal("sending", err)
				}
				status, err := p.Status()
				if err != nil {
					t.Fatal(err)
				}
				deadline := time.Unix(status.ResponseDeadline(q.Approval, q.Job), 0)
				if !deadline.After(time.Now()) {
					t.Fatal("deadline")
				}
				before, after := false, false
				d.ObserveTestCommits(func(where string, generation uint64) {
					if where == "attempts-sealed" && generation == 3 {
						before = time.Now().Before(deadline)
						switch mode {
						case "expiry":
							time.Sleep(time.Until(deadline)) // 只推进虚拟时钟，不等待真实期限。
						case "task-cancel":
							cancel()
						}
					}
					if where == "attempts" && generation == 3 {
						after = mode == "control" || mode == "late" || ctx.Err() != nil || !time.Now().Before(deadline)
					}
				})
				reply := completionReply(200, "application/json", []byte(deepResponse), q.Recipient.Profile.Name)
				late := reply.Usage
				if mode == "late" {
					reply.Usage = ""
				}
				out, err := receive(ctx, d, p, plan, a, reply)
				if err != nil || !before || !after {
					t.Fatalf("did not observe commit: before=%t after=%t err=%v", before, after, err)
				}
				if mode == "late" {
					if e := supplementReceipt(ctx, d, p, plan, c, []byte(late)); e != nil {
						t.Fatal("有效暂存期间漏记迟到用量", e)
					}
					d.ObserveTestCommits(func(where string, rev uint64) {
						if where == "attempts-sealed" && rev == 5 {
							time.Sleep(time.Until(deadline))
						}
					})
					if e := supplementReceipt(ctx, d, p, plan, c, []byte(`{"total_tokens":42}`)); e != ErrConflict {
						t.Fatal("补记时发布了过期正文", e)
					}
				}
				saved, err := readAttempt(d, a.ID)
				if err != nil || saved.usage().counts().Total != 150 {
					t.Fatal("lost receipt", err)
				}
				shouldBeStaged := mode == "control" || mode == "late"
				if !shouldBeStaged && (saved.State != invalid || saved.ResponseID == "" || saved.Answer != "") {
					t.Error("未按原尝试保留无正文回执")
				}
				if out.Staged != shouldBeStaged || (saved.Response != "") != shouldBeStaged {
					t.Errorf("mode=%s after commit state=%s staged=%t body-present=%t want-staged=%t", mode, out.State, out.Staged, saved.Response != "", shouldBeStaged)
				}
			})
		})
	}
}
