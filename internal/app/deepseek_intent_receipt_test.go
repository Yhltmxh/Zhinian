package app

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

const explicitCode = "麻烦把刚查到的那条短码换成 pgdb"
const otherCodeReply = `{"action":"code","value":"pgda"}`

// 收到原始答复只能证明服务返回过这些字节。即使持有原暂存许可，
// 会话保存入口也要按实际用途验证原句，不能跳过工作台的本机校验。
func TestIsolatedIntentAtChatCommit(t *testing.T) {
	for _, tc := range []struct {
		name, reply, step string
		valid             bool
	}{
		{"changed", otherCodeReply, policy.Understand, false},
		{"extra", `{"action":"code","value":"pgdb","row":1}`, policy.Understand, false},
		{"exact", `{"action":"code","value":"pgdb"}`, policy.Understand, true},
		{"clarify", `{"action":"clarify"}`, policy.Understand, true},
		{"text", otherCodeReply, policy.Ask, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s := &trialReplies{answers: []string{tc.reply}}
			a, wire := testIsolated(t, t.TempDir(), s, true)
			defer closeApp(t, a)
			defer a.Stop()
			id := startSession(t, a, "isolated")
			q, _ := isolatedChatPreview(t, a, id, tc.step, explicitCode)
			job := submitIsolatedChat(t, a, q)
			r := receiveChat(t, a, job)
			req, turn, e := a.restoreChat(ctx, r)
			if e != nil {
				t.Fatal(e)
			}
			raw, stage, e := model.ReadResponse(ctx, a.data, a.policy, req)
			if e != nil || raw != tc.reply {
				t.Fatal("未取得原回执", e)
			}
			turn.Answer = raw
			msg := chat.Record{Session: id, Turn: turn}
			err := msg.SaveStaged(ctx, a.data, a.policy, r.Store, stage)
			if (err == nil) != tc.valid {
				t.Error("保存入口没有按用途核实原句", err)
			}
			saved, e := chat.Load(ctx, a.data, a.policy, r.Read, id, job.ID)
			if e != nil || tc.valid && saved.Answer != raw || !tc.valid && saved.Answer != "" {
				t.Error("消息中的正式回答与核验不符", e)
			}
			s.check(t, wire, 1)
		})
	}
}

// 第二代消息的字节与原回执一致，但回答改了原句中的短码。正常流程不会写出这样的记录。
// 用独立副本验证它不能冒充合法发布，也不能阻塞无关会话。
func TestIsolatedInvalidIntentAsPublished(t *testing.T) {
	for _, action := range []string{"restore", "revoke"} {
		t.Run(action, func(t *testing.T) {
			root := t.TempDir()
			data := filepath.Join(root, "data")
			ctx := t.Context()
			s := &trialReplies{answers: []string{otherCodeReply, "另一份合成回答"}}
			a, wire := testIsolated(t, data, s, true)
			defer closeApp(t, a)
			defer a.Stop()
			id := startSession(t, a, "isolated")
			q, _ := isolatedChatPreview(t, a, id, policy.Understand, explicitCode)
			job := submitIsolatedChat(t, a, q)
			r := receiveChat(t, a, job)
			first, e := a.data.ReadSnapshot("chat", job.ID)
			var m chat.Record
			if e != nil || first.Revision != 1 || json.Unmarshal(first.Body, &m) != nil {
				t.Fatal("缺少首代", e)
			}
			path, parked := filepath.Join(data, "private", "chat", job.ID), filepath.Join(root, "original")
			if e = os.Rename(path, parked); e != nil {
				t.Fatal(e)
			}
			if _, e = a.data.SaveSnapshot("chat", job.ID, 0, first.Body); e != nil {
				t.Fatal(e)
			}
			m.Answer = otherCodeReply
			raw, e := json.Marshal(m)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = a.data.SaveSnapshot("chat", job.ID, 1, raw); e != nil {
				t.Fatal(e)
			}
			a.checkResponses(ctx)
			out, e := model.Lookup(a.data, job.ID, r.Job.Approval, r.Result)
			if e != nil || !out.Staged || !a.cleanupPending {
				t.Error("仅凭摘要将错误意图判成已发布", e)
			}
			other := startSession(t, a, "isolated")
			_, same := isolatedChatPreview(t, a, other, policy.Understand, explicitCode)
			if !same.Pending || same.Retry != "" {
				t.Error("重叠请求没有待核")
			}
			separate, _ := isolatedChatPreview(t, a, other, policy.Ask, "另一个合成问题")
			next := submitIsolatedChat(t, a, separate)
			for range 2 {
				if e = a.runChats(ctx); e != nil {
					t.Error("意图待核阻塞其他会话", e)
				}
			}
			fresh, e := a.readChatJob(next.ID)
			if e != nil || fresh.Job.State != "completed" {
				t.Fatal("独立问题停在队列", e)
			}
			if action == "revoke" {
				revokeIME(t, a, policy.ResponseGrant(job.Approval))
				a.checkResponses(ctx)
				checkClearedAttempts(t, data, 2)
				_, v := isolatedChatPreview(t, a, other, policy.Understand, explicitCode)
				if v.Pending || v.Retry == "" {
					t.Fatal("无法取回时没有另批提示")
				}
			}
			bad, e := a.data.ReadSnapshot("chat", job.ID)
			if e != nil || string(bad.Body) != string(raw) {
				t.Fatal("改变错误现场", e)
			}
			if e = os.Rename(path, filepath.Join(root, "wrong")); e != nil {
				t.Fatal(e)
			}
			if e = os.Rename(parked, path); e != nil {
				t.Fatal(e)
			}
			for range 2 {
				if e = a.runChats(ctx); e != nil {
					t.Fatal(e)
				}
				a.checkResponses(ctx)
			}
			expected := "invalid"
			if action == "revoke" {
				expected = "restricted"
			}
			got := trialTurns(t, a, id, 1)
			if got.Turns[0].Task.State != expected || got.Turns[0].Answer != "" || got.Turns[0].Hint != nil || got.Usage.All.Total.Known != "150" || a.cleanupPending {
				t.Fatal("未按原许可与原用量收尾")
			}
			ensureOmitted(t, got, "pgda")
			checkClearedAttempts(t, data, 2)
			s.check(t, wire, 2)
		})
	}
}
