package app

import (
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 旧版演示已接管这句，但在保存澄清前中断。新版即使能识别，也只能按原指纹恢复。
func TestChatDemoRecoversOriginalClarification(t *testing.T) {
	ctx := t.Context()
	a := chatDemo(t, t.TempDir())
	id := setupChat(t, a)
	q := ChatQuery{Intake: chatIntake(t, a, id), Session: id, Step: policy.Understand, Input: chat.Input{Question: explicitCode}}
	v, err := a.PreviewChat(ctx, q)
	if err != nil || v.Template != "intent-v1" {
		t.Fatal("演示协议变化", err)
	}
	j, err := a.SubmitChat(ctx, ChatSubmission{ChatQuery: q, Decision: decide(t, a, "3"), Scope: v.Scope, Ticket: v.Ticket, Dispatch: true})
	if err != nil {
		t.Fatal(err)
	}
	r, err := a.readChatJob(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	req, _, err := a.restoreChat(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.saveChatJob(r, "running"); err != nil {
		t.Fatal(err)
	}
	wait, err := model.Call(ctx, a.data, a.policy, req, model.Fixed(`{"action":"clarify"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = wait(ctx); err != nil {
		t.Fatal(err)
	}
	reopened := NewIMEDemo(a.data)
	defer reopened.Stop()
	if err = reopened.runChats(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := reopened.ChatTurns(ctx, id)
	if err != nil || len(got.Turns) != 1 || got.Turns[0].Task.State != "completed" || got.Turns[0].Hint == nil || *got.Turns[0].Hint != (chat.Intent{Action: "clarify"}) || got.Usage.All.Count != 1 {
		t.Fatal("原澄清回执丢失或变成了改码", err)
	}
}

func TestChatIntentIsNotAnAnswerOrAnInstruction(t *testing.T) {
	a := chatDemo(t, t.TempDir())
	ctx := t.Context()
	id := setupChat(t, a)
	const phrase = "刚那条的简码我想换一个，就用 pgdb 吧"
	q := ChatQuery{Intake: chatIntake(t, a, id), Session: id, Step: policy.Understand, Input: chat.Input{Question: phrase}}
	v, err := a.PreviewChat(ctx, q)
	if err != nil || !v.Recipient.Override || v.Recipient.Profile.Name != "dictionary-model" || len(v.Messages) != 2 || v.Messages[1].Content != phrase || v.Step != policy.Understand {
		t.Fatal("必须仅使用本句和词典设置", err)
	}
	c := ChatSubmission{ChatQuery: q, Decision: decide(t, a, "3"), Scope: v.Scope, Ticket: v.Ticket, Dispatch: true}
	swapped := c
	swapped.Step = ""
	if _, err := a.SubmitChat(ctx, swapped); err == nil {
		t.Fatal("意图批准不能换普通问答")
	}
	job, err := a.SubmitChat(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.runChats(ctx); err != nil {
		t.Fatal(err)
	}
	view, err := a.ChatTurns(ctx, id)
	if err != nil || len(view.Turns) != 1 {
		t.Fatal(err)
	}
	turn := view.Turns[0]
	if turn.Hint == nil || turn.Hint.Value != "pgdb" || turn.Answer != "" || turn.Task.State != "completed" || view.Usage.All.Count != 1 {
		t.Fatal("未呈现单独核对的意图建议")
	}
	for _, step := range []string{"", policy.Understand, "delete"} {
		q := ChatQuery{Intake: chatIntake(t, a, id), Session: id, Revision: 1, Step: step, Input: chat.Input{Question: phrase, History: []string{job.ID}}}
		if _, err := a.PreviewChat(ctx, q); err == nil {
			t.Fatal("不能把操作记录换入上文")
		}
	}
	normal := chatSend(t, a, id, "4", phrase, 1)
	if _, err := a.SubmitChat(ctx, normal); err != nil {
		t.Fatal(err)
	}
	if err := a.runChats(ctx); err != nil {
		t.Fatal(err)
	}
	view, err = a.ChatTurns(ctx, id)
	if err != nil || len(view.Turns) != 2 || view.Turns[1].Hint != nil || view.Turns[1].Answer == "" || view.Usage.All.Count != 2 || view.Usage.ForStep(policy.Ask).All.Count != 1 || view.Usage.ForStep(policy.Understand).All.Count != 1 {
		t.Fatal("两种用途任务和用量须分别统计", err)
	}
	words, err := a.ListModelJobs(ctx)
	if err != nil || len(words.Jobs) != 0 || words.Usage.All.Count != 0 {
		t.Fatal("问答或意图不能当成笔记词条结果", err)
	}
}

func TestChatJobsSeparatePurposesAndHideRevokedSession(t *testing.T) {
	ctx := t.Context()
	a := chatDemo(t, t.TempDir())
	id := setupChat(t, a)
	v, err := a.ChatTurns(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	j, err := a.SubmitChat(ctx, chatSend(t, a, id, "3", "问题标记", 0))
	if err != nil {
		t.Fatal(err)
	}
	list, err := a.ListChatJobs(ctx)
	if err != nil || len(list.Jobs) != 1 || list.Jobs[0].Session != id || list.Jobs[0].Task != j || list.Overall.Count != 0 {
		t.Fatal("已签收不等于已接管", err)
	}
	if err := a.runChats(ctx); err != nil {
		t.Fatal(err)
	}
	if a.ConfirmDelivery(ctx, list) == nil {
		t.Fatal("任务变更后不能返回原用量")
	}
	list, err = a.ListChatJobs(ctx)
	if err != nil || list.Overall.Count != 1 || list.Questions.All.Count != 1 || list.Intent.All.Count != 0 || list.Words.Count != 0 || a.ConfirmDelivery(ctx, list) != nil {
		t.Fatal("按用途核对总数", err)
	}
	if _, err := a.Revoke(ctx, RevokeCommand{Decision: decide(t, a, "4"), Grant: v.Session.Read}); err != nil {
		t.Fatal(err)
	}
	if a.ConfirmDelivery(ctx, list) == nil {
		t.Fatal("撤权后不能交付会话定位")
	}
	list, err = a.ListChatJobs(ctx)
	if err != nil || list.Jobs[0].Session != "" || list.Overall.Count != 1 {
		t.Fatal("撤权后只列任务元数据和用量", err)
	}
}

func TestChatHistorySurvivesMissingNoteAttempt(t *testing.T) {
	f, q, _ := setupModelPreview(t)
	a, ctx := f.a, t.Context()
	a.imeDemo = true
	j := submitted(t, a, offlineDecision(t, a, q))
	r, err := a.readModel(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.saveModel(r, "running"); err != nil {
		t.Fatal(err)
	}
	if err = a.runModels(ctx); err != nil {
		t.Fatal(err)
	}
	session, err := a.NewChat(ctx, decide(t, a, "d"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.AllowChatRead(ctx, ChatRead{Session: session, Decision: decide(t, a, "e")}); err != nil {
		t.Fatal(err)
	}
	if _, err = a.ChatTurns(ctx, session); err != nil {
		t.Fatal("旧笔记任务不能屏蔽无关会话", err)
	}
	preview, err := a.PreviewChat(ctx, ChatQuery{Intake: chatIntake(t, a, session), Session: session, Input: chat.Input{Question: "一轮无关的问题"}})
	if err != nil || preview.Pending {
		t.Fatal("不能把无关笔记当成同一问答", err)
	}
	panel, err := a.ListChatJobs(ctx)
	if err != nil || !panel.Gap {
		t.Fatal("全局核账仍需标明笔记缺口", err)
	}
}
