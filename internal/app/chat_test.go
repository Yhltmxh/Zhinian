package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/model"
)

func chatDemo(t *testing.T, dir string) *App {
	t.Helper()
	a := NewIMEDemo(openApp(t, dir).data)
	t.Cleanup(func() { a.Stop(); closeApp(t, a) })
	return a
}

func setupChat(t *testing.T, a *App) string {
	t.Helper()
	ctx := t.Context()
	c := modelChange()
	custom := c.Profiles.Global
	custom.Name = "dictionary-model"
	c.Profiles.Dictionary = &custom
	if _, err := a.SetModelSettings(ctx, c); err != nil {
		t.Fatal(err)
	}
	id, err := a.NewChat(ctx, decide(t, a, "1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.ChatTurns(ctx, id); !errors.Is(err, ErrDenied) {
		t.Fatal("未授权不能查看会话", err)
	}
	if _, err = a.AllowChatRead(ctx, ChatRead{Decision: decide(t, a, "2"), Session: id}); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestChatRequiresExplicitAccessAndIsolatedMode(t *testing.T) {
	ctx := t.Context()
	normal := openApp(t, t.TempDir())
	defer closeApp(t, normal)
	if _, err := normal.NewChat(ctx, decide(t, normal, "1")); !errors.Is(err, ErrDenied) {
		t.Fatal("普通实例不得启用模拟", err)
	}
	a := chatDemo(t, t.TempDir())
	id := setupChat(t, a)
	panel, err := a.ListChats(ctx)
	if err != nil || !panel.Simulation || len(panel.Sessions) != 1 || panel.Sessions[0].ID != id || panel.Sessions[0].Read == "" || panel.Sessions[0].Created.IsZero() {
		t.Fatal("未列出可读会话", err)
	}
	if err = a.ConfirmDelivery(ctx, panel); err != nil {
		t.Fatal(err)
	}
	view, err := a.ChatTurns(ctx, id)
	if err != nil || len(view.Turns) != 0 {
		t.Fatal("新会话必须空白", err)
	}
	if _, err = a.Revoke(ctx, RevokeCommand{Decision: decide(t, a, "3"), Grant: panel.Sessions[0].Read}); err != nil {
		t.Fatal(err)
	}
	if a.ConfirmDelivery(ctx, view) == nil || a.ConfirmDelivery(ctx, panel) == nil {
		t.Fatal("撤权后迟到视图必须丢弃")
	}
}

func chatIntake(t *testing.T, a *App, id string) string {
	t.Helper()
	c := decide(t, a, "e")
	c.RequestKey = fmt.Sprintf("a%031x", c.ExpectedRevision)
	receipt, err := a.AllowChatInput(t.Context(), ChatRead{Decision: c, Session: id})
	if err != nil {
		t.Fatal(err)
	}
	return receipt.ID
}

func chatSend(t *testing.T, a *App, id, key, text string, n uint64, selected ...string) ChatSubmission {
	t.Helper()
	q := ChatQuery{Intake: chatIntake(t, a, id), Session: id, Revision: n, Input: chat.Input{Question: text, History: selected}}
	v, err := a.PreviewChat(t.Context(), q)
	if err != nil || v.Recipient.Profile.Name != "demo-v1" || len(v.Messages) != 2+2*len(selected) || a.ConfirmDelivery(t.Context(), v) != nil {
		t.Fatal("问答预览须使用全局模型和选定的完整轮次", err)
	}
	return ChatSubmission{ChatQuery: q, Decision: decide(t, a, key), Scope: v.Scope, Ticket: v.Ticket, Retry: v.Retry, Dispatch: true}
}

func TestChatWorkerOnlyUsesApprovedTurns(t *testing.T) {
	a := chatDemo(t, t.TempDir())
	id := setupChat(t, a)
	ctx := t.Context()
	first := chatSend(t, a, id, "3", "本次活动 A 是步行，B 是骑车。请只回复收到", 0)
	changed := first
	changed.Question += "夹带"
	if _, err := a.SubmitChat(ctx, changed); err == nil {
		t.Fatal("不允许更换问题")
	}
	job, err := a.SubmitChat(ctx, first)
	if err != nil || job.State != "queued" {
		t.Fatal("第一轮签收失败", err)
	}
	if again, err := a.SubmitChat(ctx, first); err != nil || again.ID != job.ID {
		t.Fatal("丢回执重交", err)
	}
	if _, err := a.SubmitChat(ctx, changed); err == nil {
		t.Fatal("同键异参")
	}
	concurrent := first
	concurrent.RequestKey = strings.Repeat("4", 32)
	if _, err := a.SubmitChat(ctx, concurrent); err == nil {
		t.Fatal("旧修订不能分叉")
	}
	if err := a.runChats(ctx); err != nil {
		t.Fatal(err)
	}
	// 重建业务对象且沿用独占的测试数据根，不能从旧页面或内存取上文。
	a = NewIMEDemo(a.data)
	next := chatSend(t, a, id, "5", "刚才的 B 是什么？", 1, job.ID)
	calls := 0
	a.transfer = func(r model.Recipient, b string, f func(string) error) func(context.Context) model.Reply {
		calls++
		if !strings.Contains(b, "骑车") || strings.Contains(b, id) {
			t.Fatal("上文遗漏或夹带标识")
		}
		return model.Fixed("骑车")(r, b, f)
	}
	if _, err = a.SubmitChat(ctx, next); err != nil {
		t.Fatal(err)
	}
	if err = a.runChats(ctx); err != nil {
		t.Fatal(err)
	}
	v, err := a.ChatTurns(ctx, id)
	if err != nil || calls != 1 || len(v.Turns) != 2 || v.Turns[0].Answer != "收到" || v.Turns[1].Answer != "骑车" || v.Usage.All.Count != 2 {
		t.Fatal("重启后回答或调用次数错误", err)
	}
	if a.ConfirmDelivery(ctx, v) != nil {
		t.Fatal("无法交付")
	}
	if rep, err := a.ListModelJobs(ctx); err != nil || rep.Gap || rep.Usage.All.Count != 0 {
		t.Fatal("笔记用途不可误计问答用量", err)
	}
}

func TestChatNoForeignHistoryAndRevokedDelivery(t *testing.T) {
	a := chatDemo(t, t.TempDir())
	id := setupChat(t, a)
	ctx := t.Context()
	one, err := a.SubmitChat(ctx, chatSend(t, a, id, "3", "只回复收到", 0))
	if err != nil || a.runChats(ctx) != nil {
		t.Fatal("首轮失败", err)
	}
	next, err := a.NewChat(ctx, decide(t, a, "4"))
	if err != nil {
		t.Fatal(err)
	}
	rd, err := a.AllowChatRead(ctx, ChatRead{Session: next, Decision: decide(t, a, "5")})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{one.ID, strings.Repeat("c", 64)} {
		if _, err = a.PreviewChat(ctx, ChatQuery{Intake: chatIntake(t, a, next), Session: next, Input: chat.Input{Question: "换入上文", History: []string{id}}}); err == nil {
			t.Error("不能跨会话或伪造历史")
		}
	}
	v, err := a.PreviewChat(ctx, ChatQuery{Intake: chatIntake(t, a, next), Session: next, Input: chat.Input{Question: "只看本句"}})
	if err != nil || len(v.Messages) != 2 {
		t.Fatal("独立会话", err)
	}
	if _, err = a.Revoke(ctx, RevokeCommand{Decision: decide(t, a, "6"), Grant: rd.ID}); err != nil {
		t.Fatal(err)
	}
	if a.ConfirmDelivery(ctx, v) == nil {
		t.Fatal("撤回后不能交付原预览")
	}
}

func TestChatStopsAndKeepsUnknownAcrossRestart(t *testing.T) {
	for _, when := range []string{"before", "revoke", "after", "lost"} {
		t.Run(when, func(t *testing.T) {
			a := chatDemo(t, t.TempDir())
			id := setupChat(t, a)
			ctx := t.Context()
			c := chatSend(t, a, id, "3", "只回复收到", 0)
			job, err := a.SubmitChat(ctx, c)
			if err != nil {
				t.Fatal(err)
			}
			stop := func(rev uint64) {
				cmd := ModelCancellation{Job: job.ID, CancelCommand: CancelCommand{All: true, RequestKey: strings.Repeat("a", 32), ExpectedRevision: rev}}
				for range 2 {
					if got, err := a.CancelChat(ctx, cmd); err != nil || !got.Cancelled {
						t.Fatal("停止结果不一致", err)
					}
				}
			}
			calls := 0
			a.transfer = func(model.Recipient, string, func(string) error) func(context.Context) model.Reply {
				calls++
				return func(work context.Context) model.Reply {
					if when == "after" {
						stop(2)
						if work.Err() == nil {
							t.Fatal("未停止等待")
						}
					}
					return model.Reply{Finish: "timeout"}
				}
			}
			switch when {
			case "before":
				stop(1)
			case "revoke":
				if _, err = a.Revoke(ctx, RevokeCommand{Decision: decide(t, a, "4"), Grant: job.Approval}); err != nil {
					t.Fatal(err)
				}
			}
			if err = a.runChats(ctx); err != nil {
				t.Fatal(err)
			}
			a = NewIMEDemo(a.data)
			if err = a.runChats(ctx); err != nil {
				t.Fatal(err)
			}
			v, err := a.ChatTurns(ctx, id)
			if err != nil || len(v.Turns) != 1 || v.Turns[0].Answer != "" {
				t.Fatal("停止后不应获得回答", err)
			}
			if when == "before" || when == "revoke" {
				if calls != 0 || len(v.Usage.Tasks) != 0 {
					t.Fatal("接管前停止必须零尝试")
				}
			} else {
				if calls != 1 || v.Turns[0].Task.State != "unknown" {
					t.Fatal("送达不明不能重发")
				}
				again, err := a.PreviewChat(ctx, ChatQuery{Intake: chatIntake(t, a, id), Session: id, Revision: 1, Input: c.Input})
				if err != nil || !again.Pending {
					t.Fatal("换轮次不能绕过未决尝试", err)
				}
			}
		})
	}
}

func TestChatRecoveryUsesOnlyOriginalAttempt(t *testing.T) {
	for _, cut := range []string{"missing", "sending", "received", "answered", "revokedAfterAnswer"} {
		t.Run(cut, func(t *testing.T) {
			a := chatDemo(t, t.TempDir())
			id := setupChat(t, a)
			ctx := t.Context()
			cmd := chatSend(t, a, id, "3", "只回复收到", 0)
			j, err := a.SubmitChat(ctx, cmd)
			if err != nil {
				t.Fatal(err)
			}
			// 模拟任务已经签收但主循环尚未保存最终回执时的四个断点。
			r, err := a.readChatJob(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			req, turn, err := a.restoreChat(ctx, r)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = a.saveChatJob(r, "running"); err != nil {
				t.Fatal(err)
			}
			if cut == "missing" {
				ordinary := New(a.data)
				other := startSession(t, ordinary, "local")
				if view, e := ordinary.ChatTurns(ctx, other); e != nil || len(view.Turns) > 0 || view.Usage.All.Count != 0 {
					t.Fatal("切换到普通实例后原演示缺口阻断了本地会话", e)
				}
				if err := ordinary.checkModelHistory(ctx, []string{}, r.Recipient); !errors.Is(err, ErrStorage) {
					t.Fatal("未决任务未阻止新的派发", err)
				}
			}
			if cut != "missing" {
				wait, err := model.Call(ctx, a.data, a.policy, req, model.Fixed("收到"))
				if err != nil {
					t.Fatal(err)
				}
				if cut != "sending" {
					if _, err = wait(ctx); err != nil {
						t.Fatal(err)
					}
				}
				if cut == "answered" || cut == "revokedAfterAnswer" {
					turn.Answer = "收到"
					msg := chat.Record{Session: id, Turn: turn}
					if err = msg.Save(ctx, a.data, a.policy, r.Store); err != nil {
						t.Fatal(err)
					}
					if cut == "revokedAfterAnswer" {
						if _, err := a.Revoke(ctx, RevokeCommand{Decision: decide(t, a, "4"), Grant: r.Store}); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			b := NewIMEDemo(a.data)
			b.transfer = func(model.Recipient, string, func(string) error) func(context.Context) model.Reply {
				t.Fatal("恢复不得接管")
				return nil
			}
			if err = b.runChats(ctx); err != nil {
				t.Fatal(err)
			}
			if cut == "missing" {
				gap, err := b.ListChatJobs(ctx)
				if err != nil || !gap.Gap || gap.Jobs[0].Task.State != "paused" {
					t.Fatal("缺失尝试不能当成完整统计", err)
				}
				if err = b.runChats(ctx); err != nil {
					t.Fatal(err)
				}
				stable, _ := b.ListChatJobs(ctx)
				if stable.Jobs[0].Task.Revision != gap.Jobs[0].Task.Revision {
					t.Fatal("无新证据不得反复更新")
				}
				again, err := b.PreviewChat(ctx, ChatQuery{Intake: chatIntake(t, b, id), Session: id, Revision: 1, Input: cmd.Input})
				if err == nil && !again.Pending {
					t.Fatal("已领取却缺尝试时不得再次派发相同问题")
				}
				// 用原批准在旧实例补齐缺失的合成尝试。新实例只允许核账，不能再接管。
				wait, e := model.Call(ctx, a.data, a.policy, req, model.Fixed("收到"))
				if e != nil {
					t.Fatal(e)
				}
				if _, e = wait(ctx); e != nil {
					t.Fatal(e)
				}
				if e = b.runChats(ctx); e != nil {
					t.Fatal(e)
				}
				restored, e := b.ListChatJobs(ctx)
				if e != nil || restored.Gap || restored.Overall.Count != 1 || restored.Jobs[0].Task.State != "completed" {
					t.Fatal("补齐原尝试后未重新核账", e)
				}
				return
			}
			v, err := b.ChatTurns(ctx, id)
			if err != nil || len(v.Turns) != 1 || v.Usage.All.Count != 1 {
				t.Fatal("未恢复原记录", err)
			}
			if cut == "sending" {
				if v.Turns[0].Task.State != "unknown" || v.Turns[0].Answer != "" {
					t.Fatal("发送中断应保留未决")
				}
			} else if v.Turns[0].Answer != "收到" {
				t.Fatal("只有原回执完整时可以本机续验")
			}
		})
	}
}

func TestChatResumeRunningBeforeEarlierQueuedSession(t *testing.T) {
	a := chatDemo(t, t.TempDir())
	first := setupChat(t, a)
	ctx := t.Context()
	second, err := a.NewChat(ctx, decide(t, a, "3"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.AllowChatRead(ctx, ChatRead{Session: second, Decision: decide(t, a, "4")}); err != nil {
		t.Fatal(err)
	}
	// 始终让较小号会话排队，避免测试因随机会话号偶然先处理了中断项。
	if first > second {
		first, second = second, first
	}
	running, err := a.SubmitChat(ctx, chatSend(t, a, second, "5", "先领取", 0))
	if err != nil {
		t.Fatal(err)
	}
	queued, err := a.SubmitChat(ctx, chatSend(t, a, first, "6", "后排队", 0))
	if err != nil {
		t.Fatal(err)
	}
	r, err := a.readChatJob(running.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.saveChatJob(r, "running"); err != nil {
		t.Fatal(err)
	}
	b := NewIMEDemo(a.data)
	if err = b.runChats(ctx); err != nil {
		t.Fatal("恢复不能被待领取任务挡住", err)
	}
	old, _ := b.readChatJob(running.ID)
	other, _ := b.readChatJob(queued.ID)
	if old.Job.State != "paused" || other.Job.State != "not_sent" {
		t.Fatal("不得重发或继续占用执行循环")
	}
}

func TestChatPreviewNeedsTemporaryIntake(t *testing.T) {
	a := chatDemo(t, t.TempDir())
	id := setupChat(t, a)
	ctx := t.Context()
	q := ChatQuery{Session: id, Input: chat.Input{Question: "本机预览"}}
	if _, err := a.PreviewChat(ctx, q); !errors.Is(err, ErrDenied) {
		t.Fatal("会话保存和读取不能代替临时接收", err)
	}
}
