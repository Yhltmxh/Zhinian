package app

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

const explicitCode = "麻烦把刚查到的那条短码换成 pgdb"
const otherCodeReply = `{"action":"code","value":"pgda"}`

// 按升级前的原指令、清单和签收格式生成任务，不能借新版构造器一起改写旧样本。
// 中断发生在收到澄清之后。换模板不得重发、补成改码建议或丢失这一次用量。
func TestIsolatedIntentV2ReceiptAfterUpgrade(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	s := &trialReplies{answers: []string{`{"action":"clarify"}`}}
	a, wire := testIsolated(t, root, s, true)
	id := startSession(t, a, "isolated")
	c, v := isolatedChatPreview(t, a, id, policy.Understand, explicitCode)
	status, err := a.policy.Status()
	if err != nil {
		t.Fatal(err)
	}
	session := a.chatSession(status, id)
	const old = `只识别这一句词典要求，返回一个 JSON 对象。action 仅可用 summary、find、code、clarify。find 和 code 还需 value，逐字取本句中明确指定的查询词或新短码。无法确定用 clarify。不得补充对象、调用工具或声称已执行。 仅返回 JSON。示例：{"action":"code","value":"demo"}。否定、多个新值或新旧不清时返回 {"action":"clarify"}。`
	req := model.Request{Recipient: v.Recipient, Dialogue: &policy.Dialogue{
		Session: id, Version: chatDigest(c.ChatQuery), Read: session.Read, Store: session.Store,
		Step: policy.Understand, Template: "intent-v2", Messages: []policy.Message{{Role: "system", Content: old}, {Role: "user", Content: c.Question}},
	}}
	plan, err := req.Plan()
	if err != nil {
		t.Fatal(err)
	}
	c.Scope = plan.Digest()
	c.Ticket, err = a.policy.PreviewChat(ctx, c.head(), plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := req.ResultKey()
	if err != nil {
		t.Fatal(err)
	}
	grant, _, err := a.policy.ApproveIsolated(ctx, c.command(policy.Offline), plan, c.Scope, c.Ticket, true)
	if err != nil {
		t.Fatal(err)
	}
	job := ModelJob{ID: policy.OfflineJob(c.ExpectedIdentity, c.RequestKey), Approval: grant.ID, Model: v.Recipient.Profile.Name, Created: time.Now().UTC()}
	msg := chat.Record{Session: id, Turn: chat.Turn{Job: job.ID, Input: c.Input}}
	if err = msg.Save(ctx, a.data, a.policy, session.Store); err != nil {
		t.Fatal(err)
	}
	rec := chatRecord{
		Schema: 1, Job: job, Session: id, Intake: c.Intake, Seq: 1, Step: c.Step, Read: session.Read, Store: session.Store,
		Recipient: v.Recipient, Input: c.Input.Digest(), Evidence: plan.Evidence()[0], Scope: c.Scope, Result: key, Command: chatDigest(c),
	}
	if _, err = a.saveChatJob(rec, "queued"); err != nil {
		t.Fatal(err)
	}
	// 即便只换版本号且原问题完全一致，旧批准也不能用于新指令。
	swapped := rec
	swapped.IntentTemplate = "intent-v3"
	if _, _, err = a.restoreChat(ctx, swapped); err != ErrConflict {
		t.Fatal("改换旧任务的模板后仍能重建原请求", err)
	}
	receiveChat(t, a, job)
	s.check(t, wire, 1)
	a.Stop()
	closeApp(t, a)

	next := &trialReplies{}
	b, fresh := testIsolated(t, root, next, false)
	defer closeApp(t, b)
	defer b.Stop()
	if err = b.runChats(ctx); err != nil {
		t.Fatal(err)
	}
	view := trialTurns(t, b, id, 1)
	row := view.Turns[0]
	if row.Task.State != "completed" || row.Hint == nil || *row.Hint != (chat.Intent{Action: "clarify"}) || view.Usage.All.Total.Known != "150" {
		t.Fatal("升级后未按原批准核对澄清与用量", row.Task.State)
	}
	if again, e := b.SubmitChat(ctx, c); e != nil || again != row.Task {
		t.Fatal("旧命令重交没有查回原任务", e)
	}
	enableTestKeys(t, b)
	_, preview := isolatedChatPreview(t, b, id, policy.Understand, explicitCode)
	if preview.Template != "intent-v3" || v.Scope == c.Scope || preview.Messages[0].Content == old {
		t.Fatal("新预览仍在使用旧批准或旧指令")
	}
	next.check(t, fresh, 0)
}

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
