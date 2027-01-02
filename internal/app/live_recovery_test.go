package app

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 同一数据根先出现送达不明，再切到本机试用。恢复正式模式后即使换了钥和会话，
// 仍只能核对第一份尝试，不能拿试用回答解锁。两个模式分别检查实收数和账目。
func TestLiveUnknownAcrossModes(t *testing.T) {
	for _, method := range []string{"cancel", "revoke", "stage", "disconnect"} {
		t.Run(method, func(t *testing.T) {
			ctx := t.Context()
			q := "这句合成材料已在本机接管"
			data := t.TempDir()
			var hit atomic.Int64
			ready := make(chan struct{})
			release := make(chan struct{})
			resume := sync.OnceFunc(func() { close(release) })
			live, closeServer, err := model.NewServiceTrial(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if hit.Add(1) != 1 {
					t.Error("重复送达")
					w.WriteHeader(400)
					return
				}
				_, _ = io.Copy(io.Discard, r.Body)
				close(ready)
				select {
				case <-release:
				case <-r.Context().Done():
				}
				panic(http.ErrAbortHandler)
			}))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(closeServer)
			defer resume()
			a := NewDeepSeek(openApp(t, data).data, live)
			enableService(t, a)
			id := startSession(t, a, "live")
			job := liveTurn(t, a, id, policy.Ask, q)
			done := make(chan error, 1)
			go func() { done <- a.runChats(ctx) }()
			select {
			case <-ready:
			case <-time.After(5 * time.Second):
				t.Fatal("接收端未收到本次请求")
			}
			if method == "cancel" {
				_, err = a.CancelChat(ctx, ModelCancellation{Job: job.ID, CancelCommand: CancelCommand{RequestKey: strings.Repeat("0", 32), ExpectedRevision: 2, All: true}})
				if err != nil {
					t.Fatal(err)
				}
			}
			if method == "revoke" {
				revokeIME(t, a, job.Approval)
			}
			if method == "stage" {
				revokeIME(t, a, policy.ResponseGrant(job.Approval))
			}
			resume()
			select {
			case err = <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("中断后传输没有结束")
			}

			v := trialTurns(t, a, id, 1)
			if live.Handoffs() != 1 || hit.Load() != 1 || v.Usage.Simulation || v.Usage.All.Uncertain != 1 || v.Turns[0].Task.State != "unknown" {
				t.Fatal("没有按唯一尝试保留送达不明")
			}
			a.Stop()
			closeApp(t, a)

			s := &trialReplies{answers: []string{"合成回执"}}
			m, tr := testIsolated(t, data, s, false)
			hiddenChat(t, m, id)
			_, err = m.ChangeModelKey(ctx, KeyChange{Revision: 1, Slot: "global", Action: "memory"})
			if err != nil {
				t.Fatal(err)
			}
			simID := startSession(t, m, "isolated")
			cmd, p := isolatedChatPreview(t, m, simID, policy.Ask, q)
			if p.Pending || p.Retry != "" {
				t.Fatal("正式未决影响模拟")
			}
			submitIsolatedChat(t, m, cmd)
			if err = m.runChats(ctx); err != nil {
				t.Fatal(err)
			}
			j, e := m.ListChatJobs(ctx)
			if e != nil || j.Gap || j.Live || !j.Simulation || j.Overall.Count != 1 || j.Overall.Uncertain != 0 || j.Overall.Total.Known != "150" || len(j.Jobs) != 1 {
				t.Fatal("试用用量混入其他请求")
			}
			s.check(t, tr, 1)
			m.Stop()
			closeApp(t, m)

			b, check := liveApp(t, data, "不得送达", nil)
			defer closeApp(t, b)
			defer b.Stop()
			enableService(t, b)
			if err = b.runChats(ctx); err != nil {
				t.Fatal(err)
			}
			if _, e = b.ChatTurns(ctx, simID); e == nil {
				t.Fatal("正式模式读到了试用会话")
			}
			j, e = b.ListChatJobs(ctx)
			if e != nil || j.Gap || !j.Live || j.Simulation || j.Overall.Count != 1 || j.Overall.Uncertain != 1 || j.Overall.Total.Known != "" || len(j.Jobs) != 1 {
				t.Fatal("正式用量混入其他请求")
			}
			retryID := startSession(t, b, "live")
			query := ChatQuery{Intake: chatIntake(t, b, retryID), Session: retryID, Step: policy.Ask, Input: chat.Input{Question: q}}
			preview, e := b.PreviewChat(ctx, query)
			if e != nil || !preview.Pending {
				t.Fatal("重新授权后丢失了原未决拦截")
			}
			_, e = b.SubmitChat(ctx, ChatSubmission{Decision: imeDecision(t, b), ChatQuery: query, Scope: preview.Scope, Ticket: preview.Ticket, Dispatch: true, Stage: true, Charge: true})
			if e == nil {
				t.Fatal("未决却重发")
			}
			if e = b.runChats(ctx); e != nil {
				t.Fatal(e)
			}
			check(0)
		})
	}
}

// 空白词表允许先按原批次暂缓一项，另选一项生成首版，审阅和查词都不再派发。
func TestLiveFirstDictionaryFromOneNote(t *testing.T) {
	const body = "[{\"ref\":\"s1\",\"field\":\"title\",\"text\":\"重庆银行接口联调\"},{\"ref\":\"s2\",\"field\":\"tag\",\"text\":\"PostgreSQL\"}]"
	root, dir := t.TempDir(), t.TempDir()
	a, count := liveApp(t, root, trialObject, []string{body})
	defer closeApp(t, a)
	defer a.Stop()
	enableService(t, a)
	const note = "---\ntitle: 重庆银行接口联调\ntags:\n  - PostgreSQL\n  - 内部样本\n---\n正文不参与挑词。"
	if os.WriteFile(filepath.Join(dir, "合成编号.md"), []byte(note), 0600) != nil {
		t.Fatal("准备失败")
	}
	if _, err := a.data.OpenVault(dir); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	loc, e := a.Directories(ctx)
	if e != nil {
		t.Fatal(e)
	}
	r, e := a.AllowDirectory(ctx, DirectoryCommand{Decision: imeDecision(t, a), Kind: "vault", ID: loc.Vault.ID})
	if e != nil {
		t.Fatal(e)
	}
	list, e := a.ListIMENotes(ctx, IMENoteList{ID: loc.Vault.ID, Read: r.ID})
	if e != nil || len(list.Items) != 1 || a.ConfirmDelivery(ctx, list) != nil {
		t.Fatal("未取得唯一笔记", e)
	}
	f := noteCase{a: a, data: root, file: filepath.Join(dir, "合成编号.md"), note: IMENote{Note: list.Items[0].ID, Read: r.ID}}
	selected := f.choose(t)
	p, e := a.PreviewModel(ctx, selected)
	if e != nil || a.ConfirmDelivery(ctx, p) != nil {
		t.Fatal(e)
	}
	cmd := modelDecision(t, a, selected, p)
	cmd.Simulation = false
	j := submitted(t, a, ModelSubmission{ModelApproval: cmd, Dispatch: true, Stage: true, Charge: true})
	if e = a.runModels(ctx); e != nil {
		t.Fatal(e)
	}
	q := ModelReview{Job: j.ID}
	pending, e := a.ModelCandidates(ctx, q)
	if e != nil || a.ConfirmDelivery(ctx, pending) != nil || pending.Saved || len(pending.Items) != 0 {
		t.Fatal("提前读取", e)
	}
	permit := IMEResultPermit{Decision: imeDecision(t, a), ID: pending.ID, IMEInput: pending.IMEInput}
	if _, e = a.SaveIMEResult(ctx, permit); e != nil {
		t.Fatal(e)
	}
	permit.Decision = imeDecision(t, a)
	if _, e = a.AllowIMEResult(ctx, permit); e != nil {
		t.Fatal(e)
	}
	review, e := a.ModelCandidates(ctx, q)
	if e != nil || a.ConfirmDelivery(ctx, review) != nil || len(review.Items) != 2 {
		t.Fatal("无候选", e)
	}
	if _, e = a.ReviewIME(ctx, reviewCmd(review, 2, "hold", "c")); e != nil {
		t.Fatal(e)
	}
	d := startSession(t, a, "live")
	v := askDictionary(t, a, d, "查 PostgreSQL")
	if len(v.Candidates) != 1 || v.Candidates[0].Mode != "live" || v.Candidates[0].State != "held" {
		t.Fatal("无词表时对话没有同批候选", v.Status, len(v.Candidates))
	}
	rows := []draftRow{suggestedRow(t, review.Items[0], 1)}
	save := commitRows(t, a, acceptRows(t, a, IMERef{}, rows))
	if save.Version != 1 {
		t.Fatal("初版不是1")
	}
	ready := openVersion(t, a, allowVersion(t, a, 1))
	if len(ready.Traces) != 1 || ready.Traces[0].Mode != "live" {
		t.Fatal("缺少正式出处")
	}
	checkCleared(t, root)
	count(1)
}
