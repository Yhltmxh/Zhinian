package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 原尝试可核账，清理后暂时缺少原消息。另批同一句或提交无关问题均须能独立完成。
func TestIsolatedRetryWhileTurnUnavailable(t *testing.T) {
	for _, step := range []string{policy.Ask, policy.Understand} {
		for _, cut := range []string{"received", "saved", "clearing"} {
			t.Run(step+"/"+cut, func(t *testing.T) {
				root := forceIsolatedStop(t, step, cut)
				ctx, data := t.Context(), filepath.Join(root, "data")
				question, answer := stopSample(step)
				s := &trialReplies{answers: []string{answer, "合成答复"}}
				a, wire, r := reopenTrialTurn(t, root, s)
				path, parked := filepath.Join(data, "private", "chat", r.Job.ID), filepath.Join(root, "unavailable")
				if e := os.Rename(path, parked); e != nil {
					t.Fatal(e)
				}
				revokeIME(t, a, policy.ResponseGrant(r.Job.Approval))
				a.checkResponses(ctx)
				checkCleared(t, data)
				enableTestKeys(t, a)
				for i, q := range []struct{ step, text string }{{step, question}, {policy.Ask, "另一份合成问题"}} {
					id := startSession(t, a, "isolated")
					cmd, v := isolatedChatPreview(t, a, id, q.step, q.text)
					if v.Pending || (v.Retry != "") != (i == 0) {
						t.Fatal("另批风险依据与原问题不符")
					}
					fresh := submitIsolatedChat(t, a, cmd)
					for range 2 {
						if e := a.runChats(ctx); e != nil {
							t.Error("恢复旧消息阻碍了新会话执行", e)
						}
					}
					current, e := a.readChatJob(fresh.ID)
					if e != nil || current.Job.State != "completed" {
						t.Error("已签收的任务一直未执行", current.Job.State)
					}
					original, e := a.readChatJob(r.Job.ID)
					if e != nil || original.Job != r.Job {
						t.Fatal("缺少原消息仍将旧任务判为已结算", e)
					}
				}
				s.check(t, wire, 2)
				if e := os.Rename(parked, path); e != nil {
					t.Fatal(e)
				}
				for range 2 {
					if e := a.runChats(ctx); e != nil {
						t.Fatal(e)
					}
				}
				original, e := a.readChatJob(r.Job.ID)
				if e != nil || cut == "received" && original.Job.State != "restricted" || cut != "received" && original.Job.State != "completed" {
					t.Fatal("原消息恢复后未按原尝试补判", e)
				}
				checkClearedAttempts(t, data, 3)
				report, e := model.UsageReport(ctx, a.data)
				if e != nil || len(report.Tasks) != 3 || report.All.Total.Known != "452" {
					t.Fatal("恢复后用量与三次尝试不符", e)
				}
				s.check(t, wire, 2)
			})
		}
	}
}
