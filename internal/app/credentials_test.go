package app

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/ime"
	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func deepChange() ModelChange {
	global := model.Profile{Provider: "DeepSeek", Account: "合成全局", Endpoint: "https://api.deepseek.com/chat/completions", Protocol: "chat-completions", Name: "deepseek-flash", ContextTokens: 65536, OutputTokens: 2048}
	dict := global
	dict.Name, dict.Account = "deepseek-v4-pro", "合成词典"
	return ModelChange{RequestKey: strings.Repeat("e", 32), Profiles: model.Profiles{Global: global, Dictionary: &dict}}
}

func startSession(t *testing.T, a *App, mode string) string {
	t.Helper()
	id, err := a.StartChat(t.Context(), ChatStart{Decision: imeDecision(t, a), Mode: mode})
	if err != nil {
		t.Fatal("无法建立授权会话", err)
	}
	if _, err = a.ChatTurns(t.Context(), id); !errors.Is(err, ErrDenied) {
		t.Fatal("保存不能替代阅读", err)
	}
	if _, err = a.AllowChatRead(t.Context(), ChatRead{Decision: imeDecision(t, a), Session: id}); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestOrdinaryChatAndDictionaryWithoutSettings(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	a := openApp(t, dir)
	id := startSession(t, a, "local")
	if _, err := a.ChatTurns(ctx, id); err != nil {
		t.Fatal("空白实例须能打开", err)
	}
	saveRows(t, a, IMERef{}, []ime.Row{{ID: strings.Repeat("1", 32), Kind: "phrase", Text: "知年评估", Code: "znpg", Selected: true}})
	allowVersion(t, a, 1)
	found := askDictionary(t, a, id, "查短码 znpg")
	if len(found.Entries) != 1 {
		t.Fatal("缺少本机词条")
	}
	q := followDictionary(t, a, id, found.Entries[0].Ref, "把它的短码改成 pgdb")
	ref := startEdit(t, a, q, found.Entries[0].Ref)
	v := editView(t, a, ref)
	if _, err := a.SaveIME(ctx, editSave(t, a, v)); err != nil {
		t.Fatal(err)
	}
	allowVersion(t, a, 2)
	closeApp(t, a)
	a = openApp(t, dir)
	defer closeApp(t, a)
	list, err := a.ListChats(ctx)
	if err != nil || list.Simulation || list.Mode != "local" || len(list.Sessions) != 1 || list.Sessions[0].ID != id {
		t.Fatal("重启后会话不完整", err)
	}
	if found = askDictionary(t, a, id, "查短码 pgdb"); found.Version != 2 || len(found.Entries) != 1 || found.Entries[0].Text != "知年评估" {
		t.Fatal("本机修改后未读到新版")
	}
	if _, err = a.PreviewChat(ctx, ChatQuery{Session: id, Intake: chatIntake(t, a, id), Input: chat.Input{Question: "不配置模型"}}); err == nil {
		t.Fatal("未设置时不能预览发送")
	}
	hiddenChat(t, NewIMEDemo(a.data), id)
}

func hiddenChat(t *testing.T, a *App, id string) {
	t.Helper()
	ctx := t.Context()
	list, err := a.ListChats(ctx)
	if err != nil || len(list.Sessions) != 0 {
		t.Fatal("跨模式列出历史", err)
	}
	if _, err = a.ChatTurns(ctx, id); !errors.Is(err, ErrDenied) {
		t.Fatal("跨模式读会话", err)
	}
	if _, err = a.AllowChatRead(ctx, ChatRead{Decision: imeDecision(t, a), Session: id}); !errors.Is(err, ErrDenied) {
		t.Fatal("跨模式授予阅读", err)
	}
	for _, permit := range []func() error{
		func() error {
			_, e := a.AllowDictionaryInput(ctx, DictionaryAccess{Head: imeDecision(t, a).head(), Session: id})
			return e
		},
		func() error {
			_, e := a.AllowEditInput(ctx, DictionaryAccess{Head: imeDecision(t, a).head(), Session: id})
			return e
		},
	} {
		if !errors.Is(permit(), ErrDenied) {
			t.Fatal("跨模式取得会话接收许可")
		}
	}
}

func TestDeepSeekSmallInputCapacity(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	q := f.choose(t)
	c := deepChange()
	c.Profiles.Dictionary = nil
	c.Profiles.Global.ContextTokens, c.Profiles.Global.OutputTokens = 1024, 1023
	if _, err := a.SetModelSettings(ctx, c); err != nil {
		t.Fatal(err)
	}
	if _, err := model.SetKey(ctx, a.data, model.KeyChange{Revision: 1, Slot: "global", Action: "memory"}, local.TrialKey()); err != nil {
		t.Fatal(err)
	}
	if _, err := a.PreviewModel(ctx, q); !errors.Is(err, ErrChatLength) {
		t.Error("笔记请求超出上下文没有提示缩减", err)
	}
	id := startSession(t, a, "local")
	query := ChatQuery{Session: id, Intake: chatIntake(t, a, id), Input: chat.Input{Question: "字"}}
	if _, err := a.PreviewChat(ctx, query); !errors.Is(err, ErrChatLength) {
		t.Error("问答超出上下文没有提示缩减", err)
	}
	if report, err := model.UsageReport(ctx, a.data); err != nil || len(report.Tasks) != 0 {
		t.Fatal("超限发生了接管")
	}
}

func TestOrdinaryDeepSeekPreviewsOnly(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	q := f.choose(t)
	if _, err := a.SetModelSettings(ctx, deepChange()); err != nil {
		t.Fatal(err)
	}
	if _, err := model.SetKey(ctx, a.data, model.KeyChange{Revision: 1, Slot: "global", Action: "memory"}, local.TrialKey()); err != nil {
		t.Fatal(err)
	}
	access, err := a.ModelAccess(ctx)
	if err != nil || access.Mode != "local" || access.Keys.Global.State != "memory" || access.Keys.Dictionary.State != "missing" {
		t.Fatal("凭据状态或模式错误", err)
	}
	ensureOmitted(t, access, "ZHINIAN-OFFLINE-", "Bearer", "合成全局")
	if _, err = a.PreviewModel(ctx, q); err == nil {
		t.Fatal("词典缺钥时不能用全局账号")
	}
	if _, err = model.SetKey(ctx, a.data, model.KeyChange{Revision: 1, Slot: "dictionary", Action: "memory"}, local.TrialKey()); err != nil {
		t.Fatal(err)
	}
	word, err := a.PreviewModel(ctx, q)
	if err != nil || word.Offline || word.Recipient.Mode != "local" || !word.Recipient.Override || word.Template.Version != "2" || a.ConfirmDelivery(ctx, word) != nil {
		t.Fatal("笔记预览使用的凭据或模板错误", err)
	}
	id := startSession(t, a, "local")
	for _, step := range []string{policy.Ask, policy.Understand} {
		query := ChatQuery{Session: id, Step: step, Intake: chatIntake(t, a, id), Input: chat.Input{Question: "请核对本机预览"}}
		v, e := a.PreviewChat(ctx, query)
		if e != nil || v.Recipient.Mode != "local" || v.Recipient.Override != (step == policy.Understand) || v.Recipient.KeyVersion == "" || a.ConfirmDelivery(ctx, v) != nil {
			t.Fatal("普通实例预览错误", e)
		}
		if _, e = a.SubmitChat(ctx, ChatSubmission{ChatQuery: query, Decision: imeDecision(t, a), Scope: v.Scope, Ticket: v.Ticket, Dispatch: true}); !errors.Is(e, ErrDenied) {
			t.Fatal("普通实例不得提交", e)
		}
	}
	if calls, e := model.UsageReport(ctx, a.data); e != nil || calls.All.Count != 0 {
		t.Fatal("普通实例发生尝试", e)
	}
}

func isolatedApp(t *testing.T, d *local.Data, h http.Handler) (*App, *model.Trial) {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	trial, err := model.NewTrial(srv)
	if err != nil {
		t.Fatal(err)
	}
	a, err := NewIsolated(d, trial)
	if err != nil {
		t.Fatal(err)
	}
	return a, trial
}

func TestIsolatedKeysInvalidatePreviews(t *testing.T) {
	ctx := t.Context()
	normal := openApp(t, t.TempDir())
	defer closeApp(t, normal)
	if _, e := NewIsolated(normal.data, nil); e == nil {
		t.Fatal("没有测试装配不能开启接收端")
	}
	a, wire := isolatedApp(t, normal.data, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("设置或预览发出请求") }))
	for _, instance := range []*App{normal, NewIMEDemo(normal.data), a} {
		jobs, err := instance.ListChatJobs(ctx)
		if err != nil || jobs.Simulation != (instance.mode() != "local") || jobs.Questions.Simulation != jobs.Simulation || jobs.Intent.Simulation != jobs.Simulation {
			t.Error("空任务页与当前模式不符", instance.mode(), err)
		}
	}
	if _, e := a.SetModelSettings(ctx, modelChange()); e == nil {
		t.Fatal("隔离模式不能保存演示地址")
	}
	if _, e := a.SetModelSettings(ctx, deepChange()); e != nil {
		t.Fatal(e)
	}
	change := KeyChange{Revision: 1, Slot: "global", Action: "memory"}
	first, e := a.ChangeModelKey(ctx, change)
	if e != nil || first.Mode != "isolated" || first.Keys.Global.State != "memory" || first.Keys.Global.Version == "" {
		t.Fatal("未启用隔离合成凭据", e)
	}
	if _, e = a.ChangeModelKey(ctx, change); !errors.Is(e, ErrConflict) {
		t.Fatal("旧页面不能盖掉更新", e)
	}
	id := startSession(t, a, "isolated")
	query := ChatQuery{Session: id, Intake: chatIntake(t, a, id), Input: chat.Input{Question: "只预览"}}
	v, e := a.PreviewChat(ctx, query)
	if e != nil || v.Recipient.Mode != "isolated" || v.Recipient.Target != wire.Target() || a.ConfirmDelivery(ctx, v) != nil {
		t.Fatal("未绑定隔离接收端", e)
	}
	change.Expected = first.Keys.Global.Version
	next, e := a.ChangeModelKey(ctx, change)
	if e != nil || next.Keys.Global.Version == change.Expected || a.ConfirmDelivery(ctx, v) == nil {
		t.Fatal("同名换钥旧预览未失效", e)
	}
	change.Expected, change.Action = next.Keys.Global.Version, "remove"
	gone, e := a.ChangeModelKey(ctx, change)
	if e != nil || gone.Keys.Global.State != "missing" || wire.Handoffs() != 0 {
		t.Fatal("移除或传输次数错误", e)
	}
	if _, e = a.ChatTurns(ctx, id); e != nil {
		t.Fatal("移除后应能重开会话", e)
	}
	hiddenChat(t, normal, id)
	demo := NewIMEDemo(normal.data)
	if _, e = demo.ChangeModelKey(ctx, change); !errors.Is(e, ErrDenied) {
		t.Fatal("固定演示可操作凭据", e)
	}
	hiddenChat(t, demo, id)
}

func TestHistoryReconcilesOriginalRecipientBeforeFiltering(t *testing.T) {
	a := chatDemo(t, t.TempDir())
	id := setupChat(t, a)
	ctx := t.Context()
	job, err := a.SubmitChat(ctx, chatSend(t, a, id, "a", "本次活动 A 是步行，B 是骑车。请只回复收到", 0))
	if err != nil || a.runChats(ctx) != nil {
		t.Fatal(err)
	}
	r, err := a.readChatJob(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	// 签收副本的接收方发生变化，其余编号、用量与结果键仍与原尝试相同。
	r.Recipient.Profile.Account = "替换后的账号"
	if _, err = a.saveChatJob(r, r.Job.State); err != nil {
		t.Fatal(err)
	}
	if _, err = a.ListChatJobs(ctx); !errors.Is(err, ErrStorage) {
		t.Fatal("把原尝试记到了另一接收方", err)
	}
}

func TestOldChatAliasesMaskedAfterReconciliation(t *testing.T) {
	a := chatDemo(t, t.TempDir())
	id := setupChat(t, a)
	ctx := t.Context()
	j, err := a.SubmitChat(ctx, chatSend(t, a, id, "3", "旧版签收问题", 0))
	if err != nil {
		t.Fatal(err)
	}
	r, err := a.readChatJob(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	// 模拟旧格式中尚未接管的签收。原接收方指纹在任务内保持不变，只有交付的别名需隐藏。
	r.Recipient.Profile.Account, r.Recipient.Profile.Provider = "SK-测试组", "Bearer 合成"
	r.Recipient.Profile.Name, r.Job.Model = "sk-sample", "sk-sample"
	if _, err = a.saveChatJob(r, "not_sent"); err != nil {
		t.Fatal(err)
	}
	view, err := a.ChatTurns(ctx, id)
	if err != nil || len(view.Turns) != 1 || view.Turns[0].Question != "旧版签收问题" || a.ConfirmDelivery(ctx, view) != nil {
		t.Fatal("无法交付旧会话", err)
	}
	ensureOmitted(t, view, "SK-测试组", "Bearer 合成", "sk-sample")
	panel, err := a.ListChatJobs(ctx)
	if err != nil || len(panel.Jobs) != 1 || panel.Jobs[0].Task.Model != view.Turns[0].Recipient.Profile.Name || view.Turns[0].Task.Model != panel.Jobs[0].Task.Model {
		t.Fatal("任务的模型展示名和历史不一致", err)
	}
	ensureOmitted(t, panel, "sk-sample")
	if original, e := a.readChatJob(j.ID); e != nil || original.Recipient != r.Recipient {
		t.Fatal("交付时改写了历史", e)
	}
}
