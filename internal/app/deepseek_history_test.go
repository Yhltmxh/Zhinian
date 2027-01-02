package app

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 追问已经送达，交接前选中的首轮消息暂时失联。不能忽略上文保存，
// 也不能卡住另一个会话。原消息恢复后只可在原许可内续验。
func TestIsolatedHistoryUnavailableAfterDelivery(t *testing.T) {
	for _, action := range []string{"restore", "wrong-answer", "dispatch", "revoke", "read", "store", "cancel"} {
		t.Run(action, func(t *testing.T) {
			root := t.TempDir()
			data := filepath.Join(root, "data")
			ctx := t.Context()
			s := &trialReplies{answers: []string{"已收到蓝色路线", "乙是轮船", "独立回答"}}
			a, tr := testIsolated(t, data, s, true)
			defer closeApp(t, a)
			defer a.Stop()
			id := startSession(t, a, "isolated")
			c, _ := isolatedChatPreview(t, a, id, policy.Ask, "乙是轮船，请记住")
			first := submitIsolatedChat(t, a, c)
			if err := a.runChats(ctx); err != nil {
				t.Fatal(err)
			}
			c, _ = isolatedChatPreview(t, a, id, policy.Ask, "乙是什么？", first.ID)
			next := submitIsolatedChat(t, a, c)
			path, parked := filepath.Join(data, "private", "chat", first.ID), filepath.Join(root, "unavailable")
			originalAnswer, err := a.data.ReadSnapshot("chat", first.ID)
			if err != nil || originalAnswer.Revision != 2 {
				t.Fatal("没有首轮回答", err)
			}
			moved := false
			a.data.ObserveTestCommits(func(area string, revision uint64) {
				if area == "attempts" && revision == 3 {
					if err := os.Rename(path, parked); err != nil {
						t.Fatal(err)
					}
					moved = true
				}
			})
			if err := a.runChats(ctx); err != nil {
				t.Error("缺少上文使执行循环中断", err)
			}
			a.data.ObserveTestCommits(nil)
			if !moved || !strings.Contains(s.check(t, tr, 2)[1], "已收到蓝色路线") {
				t.Fatal("没有在已带上文的追问送达后移走原件")
			}
			r, err := a.readChatJob(next.ID)
			if err != nil || r.Job.State != "running" {
				t.Fatal("上文缺失仍结算追问", err)
			}
			if action == "wrong-answer" {
				// 仅改变已选上文的回答，任务、会话与首问均保留原值。双槽仍能通过文件检查。
				var earlier chat.Record
				if err = json.Unmarshal(originalAnswer.Body, &earlier); err != nil {
					t.Fatal(err)
				}
				for i, answer := range []string{"", "其他回答"} {
					earlier.Answer = answer
					raw, e := json.Marshal(earlier)
					if e != nil {
						t.Fatal(e)
					}
					if _, e = a.data.SaveSnapshot("chat", first.ID, uint64(i), raw); e != nil {
						t.Fatal(e)
					}
				}
			}
			other := startSession(t, a, "isolated")
			same, repeat := isolatedChatPreview(t, a, other, policy.Ask, "乙是什么？")
			if !repeat.Pending || repeat.Retry != "" {
				t.Error("原上文缺失期间未暂停重叠问题")
			}
			if _, e := a.SubmitChat(ctx, same); e == nil {
				t.Fatal("上文待核时仍可签收重叠问题")
			}
			q, _ := isolatedChatPreview(t, a, other, policy.Ask, "独立问题")
			submitIsolatedChat(t, a, q)
			for range 2 {
				if e := a.runChats(ctx); e != nil {
					t.Error("缺少上一轮阻塞独立会话", e)
				}
				a.checkResponses(ctx)
			}
			got := trialTurns(t, a, other, 1)
			if got.Turns[0].Answer != "独立回答" {
				t.Fatal("独立会话始终排队")
			}
			s.check(t, tr, 3)
			waiting, err := a.readChatJob(next.ID)
			out, e := model.Lookup(a.data, next.ID, r.Job.Approval, r.Result)
			if err != nil || e != nil || waiting.Job != r.Job || !out.Staged || !a.cleanupPending {
				t.Fatal("原任务或有权暂存发生变化", err, e)
			}
			keep := action == "restore" || action == "wrong-answer" || action == "dispatch"
			switch action {
			case "dispatch":
				revokeIME(t, a, next.Approval)
			case "revoke":
				revokeIME(t, a, policy.ResponseGrant(next.Approval))
			case "read":
				revokeIME(t, a, r.Read)
			case "store":
				revokeIME(t, a, r.Store)
			case "cancel":
				c := ModelCancellation{Job: next.ID, CancelCommand: CancelCommand{RequestKey: strings.Repeat("f", 32), All: true, ExpectedRevision: r.Job.Revision}}
				if _, e := a.CancelChat(ctx, c); e != nil {
					t.Fatal(e)
				}
			}
			a.checkResponses(ctx)
			if !keep {
				checkClearedAttempts(t, data, 3)
			}
			if action == "wrong-answer" {
				if err = os.Rename(path, filepath.Join(root, "foreign")); err != nil {
					t.Fatal(err)
				}
			}
			if err = os.Rename(parked, path); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if e := a.runChats(ctx); e != nil {
					t.Fatal(e)
				}
				a.checkResponses(ctx)
			}
			if action == "read" {
				if _, e := a.ChatTurns(ctx, id); e == nil {
					t.Fatal("撤权后仍能打开会话")
				}
				if _, e := a.AllowChatRead(ctx, ChatRead{Session: id, Decision: imeDecision(t, a)}); e != nil {
					t.Fatal(e)
				}
			}
			original := trialTurns(t, a, id, 2)
			last := original.Turns[1]
			if original.Usage.All.Total.Known != "302" || last.Job != next.ID || keep && (last.Answer != "乙是轮船" || last.Task.State != "completed") || !keep && (last.Answer != "" || last.Task.State != "restricted") {
				t.Fatal("放回上文后未按原尝试和本机权利结算")
			}
			s.check(t, tr, 3)
			checkClearedAttempts(t, data, 3)
		})
	}
}
