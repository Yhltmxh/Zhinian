package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func checkCleared(t *testing.T, root string) {
	t.Helper()
	checkClearedAttempts(t, root, 1)
}

// 按实际尝试分别检查新旧两槽和其他临时文件，不能让一笔的清理掩盖另一笔。
func checkClearedAttempts(t *testing.T, root string, attempts int) {
	t.Helper()
	slots := make(map[string]int)
	err := filepath.WalkDir(filepath.Join(root, "private", "attempts"), func(path string, item os.DirEntry, err error) error {
		if err != nil || item.IsDir() {
			return err
		}
		b, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		for _, marker := range []string{`"response":`, "NEVER_KEEP_TRACE", "ZHINIAN-OFFLINE-", "Bearer ", "RAW_TRIAL"} {
			if bytes.Contains(b, []byte(marker)) {
				t.Fatal("两代尝试中仍有暂存正文或无关标记")
			}
		}
		if item.Name() == "1.json" || item.Name() == "0.json" {
			slots[filepath.Dir(path)]++
		}
		return nil
	})
	if err != nil || len(slots) != attempts {
		t.Fatal("未完整核对每次尝试")
	}
	for _, n := range slots {
		if n != 2 {
			t.Fatal("缺少尝试快照的一代")
		}
	}
}

// 只推进到接收端已返回且原回答已暂存的时刻。后续一律交给正式恢复入口办理。
func receiveChat(t *testing.T, a *App, job ModelJob) chatRecord {
	t.Helper()
	ctx := t.Context()
	r, err := a.readChatJob(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	req, _, err := a.restoreChat(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	r, err = a.saveChatJob(r, "running")
	if err != nil {
		t.Fatal(err)
	}
	wait, err := model.Call(ctx, a.data, a.policy, req, a.trial)
	if err != nil {
		t.Fatal(err)
	}
	out, err := wait(ctx)
	if err != nil || out.State != "received" || !out.Staged {
		t.Fatal("缺少完整暂存", err)
	}
	return r
}

func TestIsolatedAfterReceivingChat(t *testing.T) {
	for _, step := range []string{policy.Ask, policy.Understand} {
		for _, action := range []string{"dispatch", "stage", "store", "read", "cancel", "expired", "saved"} {
			t.Run(step+"/"+action, func(t *testing.T) {
				ctx, root := t.Context(), t.TempDir()
				question, answer := "临时问句", "RAW_TRIAL_完整回答"
				if step == policy.Understand {
					question = "查找 RAW_TRIAL"
					answer = `{"action":"find","value":"RAW_TRIAL"}`
				}
				s := &trialReplies{answers: []string{answer}}
				a, tr := testIsolated(t, root, s, true)
				id := startSession(t, a, "isolated")
				c, v := isolatedChatPreview(t, a, id, step, question)
				job := submitIsolatedChat(t, a, c)
				r := receiveChat(t, a, job)
				cancel := ModelCancellation{Job: job.ID, CancelCommand: CancelCommand{RequestKey: strings.Repeat("f", 32), All: true, ExpectedRevision: r.Job.Revision}}
				if action == "saved" {
					out, err := model.Lookup(a.data, job.ID, job.Approval, r.Result)
					if err != nil {
						t.Fatal(err)
					}
					if state, e := a.verifyChatResponse(ctx, r, out); e != nil || state != "completed" {
						t.Fatal("正式结果没有落稳", e)
					}
				}
				switch action {
				case "dispatch":
					revokeIME(t, a, job.Approval)
				case "stage", "saved":
					revokeIME(t, a, policy.ResponseGrant(job.Approval))
				case "store":
					revokeIME(t, a, r.Store)
				case "read":
					revokeIME(t, a, r.Read)
				case "cancel":
					if _, err := a.CancelChat(ctx, cancel); err != nil {
						t.Fatal(err)
					}
				}
				s.check(t, tr, 1)
				a.Stop()
				closeApp(t, a)
				next := &trialReplies{}
				b, w := testIsolated(t, root, next, false)
				defer closeApp(t, b)
				defer b.Stop()
				if action == "expired" {
					// 仅在本地续验调用中推进虚拟时间，不让网络 I/O 或派发受测试时钟影响。
					synctest.Test(t, func(t *testing.T) {
						time.Sleep(time.Until(time.Unix(v.Ticket.Expires, 0)))
						if err := b.runChats(t.Context()); err != nil {
							t.Fatal(err)
						}
					})
				} else if err := b.runChats(ctx); err != nil {
					t.Fatal(err)
				}
				checkCleared(t, root)
				if action == "read" {
					if _, err := b.ChatTurns(ctx, id); err == nil {
						t.Fatal("撤权后交付了回答")
					}
					if _, err := b.AllowChatRead(ctx, ChatRead{Session: id, Decision: imeDecision(t, b)}); err != nil {
						t.Fatal(err)
					}
				}
				if action == "cancel" {
					if again, e := b.CancelChat(ctx, cancel); e != nil || !again.Cancelled {
						t.Fatal("取消回执丢失", e)
					}
				}
				if err := b.runChats(ctx); err != nil {
					t.Fatal(err)
				}
				view := trialTurns(t, b, id, 1)
				row := view.Turns[0]
				keep := action == "dispatch" || action == "saved"
				if keep {
					if row.Task.State != "completed" || (step == policy.Ask && row.Answer != answer) || step == policy.Understand && (row.Hint == nil || row.Hint.Value != "RAW_TRIAL") {
						t.Fatal("原结果应继续可读", row.Task.State)
					}
				} else if row.Task.State != "restricted" || row.Answer != "" || row.Hint != nil {
					t.Fatal("不应继续保存或展示回答", row.Task.State)
				}
				snap, err := b.data.ReadSnapshot("chat", job.ID)
				if err != nil || keep && snap.Revision != 2 || !keep && snap.Revision != 1 || view.Usage.All.Total.Known != "150" {
					t.Fatal("保存次数或用量不正确", err)
				}
				if again, e := b.SubmitChat(ctx, c); e != nil || again != row.Task {
					t.Fatal("回放改变了原签收", e)
				}
				// 取不回的回答仍有明确送达证据。同句改用新会话、新凭据也必须重新确认风险。
				checkRetry := func(t *testing.T) {
					enableTestKeys(t, b)
					againID := startSession(t, b, "isolated")
					retry, plan := isolatedChatPreview(t, b, againID, step, question)
					if plan.Pending || (plan.Retry == "") != keep {
						t.Fatal("重复调用风险与正式结果不符")
					}
					if !keep {
						if view.Usage.Tasks[0].Reason != "unavailable" || view.Usage.Tasks[0].State != "received" {
							t.Fatal("没有保留送达和无法取回的依据")
						}
						signed := retry
						retry.Retry = ""
						if _, err := b.SubmitChat(t.Context(), retry); err == nil {
							t.Fatal("未另批风险仍能签收相同内容")
						}
						if fresh := submitIsolatedChat(t, b, signed); fresh.ID == job.ID {
							t.Fatal("另批风险后错误复用了已丢失的回答")
						}
					}
				}
				if action == "expired" {
					// 新的预览也按到期后的时间发起，不能让测试时钟回拨。
					synctest.Test(t, func(t *testing.T) {
						time.Sleep(time.Until(time.Unix(v.Ticket.Expires, 0).Add(time.Minute)))
						checkRetry(t)
					})
				} else {
					checkRetry(t)
				}
				next.check(t, w, 0)
			})
		}
	}
}
