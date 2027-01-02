package app

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 每个副本有独立的回环服务，接收端只按顺序给出合成回答，不接触真实设置或转发请求。
type trialReplies struct {
	mu       sync.Mutex
	answers  []string
	received []string
}

func (r *trialReplies) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	b, err := io.ReadAll(io.LimitReader(req.Body, 256<<10+1))
	r.mu.Lock()
	defer r.mu.Unlock()
	n := len(r.received)
	r.received = append(r.received, string(b))
	var body struct {
		Model string `json:"model"`
	}
	if err != nil || len(b) > 256<<10 || json.Unmarshal(b, &body) != nil || (body.Model != "deepseek-flash" && body.Model != "deepseek-v4-pro") || n >= len(r.answers) || req.TLS == nil || req.URL.Path != "/chat/completions" || !strings.HasPrefix(req.Header.Get("Authorization"), "Bearer ZHINIAN-OFFLINE-") {
		w.WriteHeader(400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Request-ID", fmt.Sprintf("trial-request-%d", n+1))
	data, _ := json.Marshal(r.answers[n])
	_, _ = fmt.Fprintf(w, `{"id":"trial-%d","object":"chat.completion","model":"%s","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":%s,"reasoning_content":"NEVER_KEEP_TRACE"}}],"usage":{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d}}`, n+1, body.Model, data, 120+n, 30+n, 150+2*n)
}

func (r *trialReplies) check(t *testing.T, tr *model.Trial, count int) []string {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if tr.Handoffs() != int64(count) || len(r.received) != count {
		t.Fatalf("本机接管和实收应均为 %d，实得 %d / %d", count, tr.Handoffs(), len(r.received))
	}
	return slices.Clone(r.received)
}

func testIsolated(t *testing.T, root string, srv http.Handler, configure bool) (*App, *model.Trial) {
	t.Helper()
	base := openApp(t, root)
	a, tr := isolatedApp(t, base.data, srv)
	ctx := t.Context()
	if configure {
		if _, err := a.SetModelSettings(ctx, deepChange()); err != nil {
			t.Fatal(err)
		}
		enableTestKeys(t, a)
	}
	return a, tr
}

func enableTestKeys(t *testing.T, a *App) {
	t.Helper()
	keys, err := a.ModelAccess(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for slot, ref := range map[string]string{"global": keys.Keys.Global.Version, "dictionary": keys.Keys.Dictionary.Version} {
		if _, e := a.ChangeModelKey(t.Context(), KeyChange{Revision: keys.Keys.Revision, Slot: slot, Action: "memory", Expected: ref}); e != nil {
			t.Fatal(e)
		}
	}
}

func isolatedChatPreview(t *testing.T, a *App, id, step, text string, history ...string) (ChatSubmission, ChatPreview) {
	t.Helper()
	ctx := t.Context()
	view, err := a.ChatTurns(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	q := ChatQuery{Session: id, Intake: chatIntake(t, a, id), Revision: view.Revision, Step: step, Input: chat.Input{Question: text, History: history}}
	v, err := a.PreviewChat(ctx, q)
	if err != nil || a.ConfirmDelivery(ctx, v) != nil || v.Recipient.Mode != "isolated" || v.Step != step {
		t.Fatal("隔离预览不完整", err)
	}
	return ChatSubmission{ChatQuery: q, Decision: imeDecision(t, a), Scope: v.Scope, Ticket: v.Ticket, Retry: v.Retry, Dispatch: true, Stage: true}, v
}

func submitIsolatedChat(t *testing.T, a *App, c ChatSubmission) ModelJob {
	t.Helper()
	ctx := t.Context()
	for _, missing := range []string{"dispatch", "stage"} {
		bad := c
		if missing == "dispatch" {
			bad.Dispatch = false
		} else {
			bad.Stage = false
		}
		if _, e := a.SubmitChat(ctx, bad); e == nil {
			t.Fatal("缺少单项批准仍签收", missing)
		}
	}
	job, err := a.SubmitChat(ctx, c)
	if err != nil || job.State != "queued" || job.Revision != 1 {
		t.Fatal("没有签收隔离轮次", err)
	}
	if again, e := a.SubmitChat(ctx, c); e != nil || job != again {
		t.Fatal("丢回执后未查回原签收", e)
	}
	return job
}

func trialTurns(t *testing.T, a *App, id string, n int) ChatView {
	t.Helper()
	ctx := t.Context()
	view, err := a.ChatTurns(ctx, id)
	if err != nil || len(view.Turns) != n || len(view.Usage.Tasks) != n || a.ConfirmDelivery(ctx, view) != nil {
		t.Fatal("重查会话或用量失败", err)
	}
	return view
}

func TestIsolatedChatUsesOnlyReceivedAnswers(t *testing.T) {
	const original = "收到，仅本次使用蓝色路线。"
	const next = "B 代表骑车，沿蓝色路线出发。"
	root := t.TempDir()
	ctx := t.Context()
	s := &trialReplies{answers: []string{original}}
	a, tr := testIsolated(t, root, s, true)
	id := startSession(t, a, "isolated")
	q, v := isolatedChatPreview(t, a, id, policy.Ask, "本次活动 A 是步行，B 是骑车。请只回复收到")
	if len(v.Messages) != 2 || v.Recipient.Override {
		t.Fatal("普通问答预览混入其他内容")
	}
	first := submitIsolatedChat(t, a, q)
	s.check(t, tr, 0)
	if err := a.runChats(ctx); err != nil {
		t.Fatal(err)
	}
	v1 := trialTurns(t, a, id, 1)
	if v1.Turns[0].Answer != original || v1.Turns[0].Task.State != "completed" || v1.Usage.All.Total.Known != "150" {
		t.Fatal("未交付原回答与用量")
	}
	s.check(t, tr, 1)
	a.Stop()
	closeApp(t, a)
	s = &trialReplies{answers: []string{next}}
	b, wire := testIsolated(t, root, s, false)
	defer closeApp(t, b)
	defer b.Stop()
	if err := b.runChats(ctx); err != nil {
		t.Fatal(err)
	}
	reopened := trialTurns(t, b, id, 1)
	if reopened.Turns[0].Answer != original || reopened.Turns[0].Task != v1.Turns[0].Task {
		t.Fatal("缺少密钥时重开改变了历史")
	}
	if again, err := b.SubmitChat(ctx, q); err != nil || again != v1.Turns[0].Task {
		t.Fatal("原命令重交未命中同一任务", err)
	}
	enableTestKeys(t, b)
	second, preview := isolatedChatPreview(t, b, id, policy.Ask, "刚才的 B 是什么？", first.ID)
	if len(preview.Messages) != 4 || preview.Messages[2].Content != original || preview.Messages[1].Content != q.Question {
		t.Fatal("选中上文未按原回答组装")
	}
	submitIsolatedChat(t, b, second)
	s.check(t, wire, 0)
	if err := b.runChats(ctx); err != nil {
		t.Fatal(err)
	}
	final := trialTurns(t, b, id, 2)
	if final.Turns[1].Answer != next || final.Usage.All.Total.Known != "300" {
		t.Fatal("追问或用量错误")
	}
	got := s.check(t, wire, 1)
	if !strings.Contains(got[0], original) || strings.Contains(got[0], "NEVER_KEEP_TRACE") || strings.Contains(got[0], id) {
		t.Fatal("追问实收没有精确使用选定上文")
	}
	hiddenChat(t, New(b.data), id)
	hiddenChat(t, NewIMEDemo(b.data), id)
}

func TestIsolatedIntentLengthBeforePreview(t *testing.T) {
	s := &trialReplies{}
	a, tr := testIsolated(t, t.TempDir(), s, true)
	defer closeApp(t, a)
	defer a.Stop()
	id := startSession(t, a, "isolated")
	boundary := strings.Repeat("甲", 682) + "ab"
	_, v := isolatedChatPreview(t, a, id, policy.Understand, boundary)
	if _, err := chat.VerifyObjectIntent(v.Messages[1].Content, `{"action":"clarify"}`); err != nil {
		t.Fatal("边界内的合法澄清无法验收", err)
	}
	long := strings.Repeat("甲", 683)
	view := trialTurns(t, a, id, 0)
	q := ChatQuery{Session: id, Intake: chatIntake(t, a, id), Revision: view.Revision, Step: policy.Understand, Input: chat.Input{Question: long}}
	if p, err := a.PreviewChat(t.Context(), q); !errors.Is(err, ErrChatLength) || p.Scope != "" {
		t.Error("超过本机意图上限仍能预览", err)
	}
	isolatedChatPreview(t, a, id, policy.Ask, long)
	s.check(t, tr, 0)
}

func TestIsolatedIntentRejectsInventedOperations(t *testing.T) {
	for _, test := range []struct{ name, reply, state, action string }{
		{"code", `{"action":"code","value":"pgdb"}`, "completed", "code"},
		{"clarify", `{"action":"clarify"}`, "completed", "clarify"},
		{"fake", `{"action":"code","value":"pgdb","row":9}`, "invalid", ""},
		{"different", `{"action":"code","value":"pgda"}`, "invalid", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			s := &trialReplies{answers: []string{test.reply}}
			a, tr := testIsolated(t, t.TempDir(), s, true)
			defer closeApp(t, a)
			defer a.Stop()
			id := startSession(t, a, "isolated")
			c, v := isolatedChatPreview(t, a, id, policy.Understand, "麻烦把刚查到的那条短码换成 pgdb")
			if v.Template != "intent-v3" || !v.Recipient.Override || len(v.Messages) != 2 {
				t.Fatal("意图没有使用新模板和专用设置或混入上文")
			}
			submitIsolatedChat(t, a, c)
			if err := a.runChats(ctx); err != nil {
				t.Fatal(err)
			}
			view := trialTurns(t, a, id, 1)
			row := view.Turns[0]
			if row.Answer != "" || row.Task.State != test.state || view.Usage.All.Total.Known != "150" || test.action == "" && row.Hint != nil || test.action != "" && (row.Hint == nil || row.Hint.Action != test.action) {
				t.Fatal("意图或用量核对错误", row.Task.State)
			}
			s.check(t, tr, 1)
			ensureOmitted(t, view, "NEVER_KEEP_TRACE", "row\":9", "pgda")
		})
	}
}

func TestIsolatedChatQueueChangePreventsTransfer(t *testing.T) {
	for _, stop := range []string{"revoke", "stage", "key", "cancel", "restart"} {
		t.Run(stop, func(t *testing.T) {
			ctx := t.Context()
			s := &trialReplies{}
			a, tr := testIsolated(t, t.TempDir(), s, true)
			defer closeApp(t, a)
			id := startSession(t, a, "isolated")
			cmd, v := isolatedChatPreview(t, a, id, policy.Ask, "未交接")
			j := submitIsolatedChat(t, a, cmd)
			var err error
			switch stop {
			case "stage", "revoke":
				grant := j.Approval
				if stop == "stage" {
					grant = policy.ResponseGrant(grant)
				}
				_, err = a.Revoke(ctx, RevokeCommand{Decision: imeDecision(t, a), Grant: grant})
			case "key":
				_, err = a.ChangeModelKey(ctx, KeyChange{Revision: 1, Slot: "global", Expected: v.Recipient.KeyVersion, Action: "memory"})
			case "cancel":
				_, err = a.CancelChat(ctx, ModelCancellation{Job: j.ID, CancelCommand: CancelCommand{RequestKey: strings.Repeat("a", 32), ExpectedRevision: 1, All: true}})
			case "restart":
				a.Stop()
				a, err = NewIsolated(a.data, tr)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = a.runChats(ctx); err != nil && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			view, err := a.ChatTurns(ctx, id)
			if err != nil || len(view.Turns) != 1 || !slices.Contains([]string{"not_sent", "cancelled"}, view.Turns[0].Task.State) || view.Usage.All.Count != 0 {
				t.Fatal("队列中失效的任务仍可能发出", err)
			}
			s.check(t, tr, 0)
		})
	}
}
