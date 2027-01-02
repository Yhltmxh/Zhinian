package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 当正式消息暂时不可核时，独立核对原任务已确认的停止和会话许可。
// 只撤派发的对照须保留暂存，消息恢复后仍可按原权利完成本机保存。
func TestIsolatedCleanupDuringMissingTurn(t *testing.T) {
	for _, step := range []string{policy.Ask, policy.Understand} {
		for _, change := range []string{"cancel", "read", "store", "dispatch"} {
			t.Run(step+"/"+change, func(t *testing.T) {
				ctx, root := t.Context(), t.TempDir()
				question, answer := stopSample(step)
				s := &trialReplies{answers: []string{answer}}
				a, wire := testIsolated(t, root, s, true)
				id := startSession(t, a, "isolated")
				cmd, _ := isolatedChatPreview(t, a, id, step, question)
				j := submitIsolatedChat(t, a, cmd)
				r := receiveChat(t, a, j)
				switch change {
				case "cancel":
					c := ModelCancellation{Job: j.ID, CancelCommand: CancelCommand{RequestKey: strings.Repeat("f", 32), All: true, ExpectedRevision: r.Job.Revision}}
					if _, err := a.CancelChat(ctx, c); err != nil {
						t.Fatal(err)
					}
				case "read":
					revokeIME(t, a, r.Read)
				case "store":
					revokeIME(t, a, r.Store)
				case "dispatch":
					revokeIME(t, a, j.Approval)
				}
				s.check(t, wire, 1)
				a.Stop()
				closeApp(t, a)
				path := filepath.Join(root, "private", "chat", j.ID)
				parked := filepath.Join(root, "unavailable")
				if err := os.Rename(path, parked); err != nil {
					t.Fatal(err)
				}
				b := openApp(t, root)
				keep := change == "dispatch"
				for range 2 {
					b.checkResponses(ctx)
					out, err := model.Lookup(b.data, j.ID, j.Approval, r.Result)
					if err != nil || out.State != "received" || out.Staged != keep || out.NeedsCheck == keep {
						t.Fatal("消息失联期间未按原任务的本机权利处理暂存", err)
					}
					if !keep {
						checkCleared(t, root)
					}
				}
				closeApp(t, b)
				if err := os.Rename(parked, path); err != nil {
					t.Fatal(err)
				}
				next := &trialReplies{}
				c, tr := testIsolated(t, root, next, false)
				defer closeApp(t, c)
				defer c.Stop()
				if err := c.runChats(ctx); err != nil {
					t.Fatal(err)
				}
				checkCleared(t, root)
				snap, err := c.data.ReadSnapshot("chat", j.ID)
				if err != nil || keep && snap.Revision != 2 || !keep && snap.Revision != 1 {
					t.Fatal("消息恢复后违反本机保存决定", err)
				}
				out, err := model.Lookup(c.data, j.ID, j.Approval, r.Result)
				if err != nil || out.NeedsCheck || out.State != "received" {
					t.Fatal("未按原消息补核", err)
				}
				report, err := model.UsageReport(ctx, c.data)
				if err != nil || len(report.Tasks) != 1 || report.All.Total.Known != "150" || (report.Tasks[0].Reason == "unavailable") == keep {
					t.Fatal("原尝试的用量或重复风险不符", err)
				}
				next.check(t, tr, 0)
			})
		}
	}
}
