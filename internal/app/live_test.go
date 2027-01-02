package app

import (
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 只使用测试进程内的正式传输装配，TLS 与消息均在本机核实，不使用用户配置或平台凭据。
func liveApp(t *testing.T, root string, answer string, expected []string) (*App, func(int64)) {
	t.Helper()
	var hits atomic.Int64
	s, closeTLS, err := model.NewServiceTrial(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		body, e := io.ReadAll(io.LimitReader(r.Body, 256<<10))
		var request struct {
			Messages []policy.Message `json:"messages"`
			Model    string           `json:"model"`
		}
		if e != nil || json.Unmarshal(body, &request) != nil || len(request.Messages) != len(expected)+1 || request.Model != "deepseek-flash" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ZHINIAN-OFFLINE-3C.") {
			t.Error("实际消息数、模型或凭据槽不符")
			w.WriteHeader(400)
			return
		}
		for i, text := range expected {
			if request.Messages[i+1].Content != text {
				t.Error("实际材料与用户选择不符")
				w.WriteHeader(400)
				return
			}
		}
		raw, _ := json.Marshal(answer)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"id":"test-only","object":"chat.completion","model":"deepseek-flash","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":%s}}],"usage":{"prompt_tokens":91,"completion_tokens":29,"total_tokens":120}}`, raw)
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeTLS)
	a := NewDeepSeek(openApp(t, root).data, s)
	return a, func(n int64) {
		t.Helper()
		if s.Handoffs() != n || hits.Load() != n {
			t.Fatal("接管次数与实收不符", s.Handoffs(), hits.Load(), n)
		}
	}
}

func enableService(t *testing.T, a *App) {
	t.Helper()
	ctx := t.Context()
	v, e := a.ModelAccess(ctx)
	if e != nil || v.Mode != "live" || v.Keys.Global.State != "missing" {
		t.Fatal("未取得独立的正式实例状态", e)
	}
	if v.Keys.Revision == 0 {
		c := deepChange()
		c.Profiles.Dictionary = nil
		if _, e := a.SetModelSettings(ctx, c); e != nil {
			t.Fatal(e)
		}
	}
	cmd := KeyChange{Slot: "global", Revision: 1, Expected: v.Keys.Global.Version, Action: "memory"}
	if _, err := a.ChangeModelKey(ctx, cmd); err == nil {
		t.Fatal("旧试用页面获准改正式凭据")
	}
	cmd.Live = true
	k, e := a.ChangeModelKey(ctx, cmd)
	if e != nil || k.Keys.Global.State != "memory" {
		t.Fatal("无法取得临时合成值", e)
	}
	ensureOmitted(t, k, "ZHINIAN-OFFLINE-", "Bearer")
}

// 同槽输入在写入之前就被拒时，另一页已经接管的有效请求必须继续等回执。
func TestLiveKeyInvalidReplacementKeepsTransport(t *testing.T) {
	a, count := liveApp(t, t.TempDir(), "", nil)
	defer closeApp(t, a)
	defer a.Stop()
	enableService(t, a)
	ctx := t.Context()
	r, err := model.ResolveLive(a.data, false)
	if err != nil {
		t.Fatal(err)
	}
	stops := 0
	a.inFlight = modelFlight{recipient: r, stopTransport: func() { stops++ }}
	defer func() { a.inFlight = modelFlight{} }()
	cmd := KeyChange{Slot: "global", Live: true, Action: "protect", Revision: r.Revision, Expected: r.KeyVersion}
	if _, err := a.EnterModelKey(ctx, cmd, "ZHINIAN-OFFLINE-3C."+strings.Repeat("a", 120)); err == nil {
		t.Fatal("预设接受了超限输入")
	}
	if current, err := model.ResolveLive(a.data, false); err != nil || current != r || stops != 0 {
		t.Fatal("未写入的新值打断了原凭据的在途回答")
	}
	cmd.Action = "remove"
	if _, err := a.ChangeModelKey(ctx, cmd); err != nil || stops != 1 {
		t.Fatal("成功移除后未中止旧请求")
	}
	count(0)
}

func liveTurn(t *testing.T, a *App, id, step, text string, history ...string) ModelJob {
	t.Helper()
	ctx := t.Context()
	v, e := a.ChatTurns(ctx, id)
	if e != nil {
		t.Fatal(e)
	}
	q := ChatQuery{Session: id, Intake: chatIntake(t, a, id), Revision: v.Revision, Step: step, Input: chat.Input{Question: text, History: history}}
	preview, e := a.PreviewChat(ctx, q)
	if e != nil || preview.Recipient.Mode != "live" || a.ConfirmDelivery(ctx, preview) != nil {
		t.Fatal("无法核对正式预览", e)
	}
	wantTemplate := "ask-v1"
	if step == policy.Understand {
		wantTemplate = "intent-v2"
	}
	raw, e := json.Marshal(preview)
	if e != nil || !strings.Contains(string(raw), `"template":"`+wantTemplate+`"`) {
		t.Fatal("预览缺少本轮实际模板版本", e)
	}
	c := ChatSubmission{ChatQuery: q, Decision: imeDecision(t, a), Scope: preview.Scope, Ticket: preview.Ticket, Dispatch: true, Stage: true, Charge: true}
	for _, missing := range []string{"send", "stage", "charge"} {
		bad := c
		switch missing {
		case "send":
			bad.Dispatch = false
		case "stage":
			bad.Stage = false
		case "charge":
			bad.Charge = false
		}
		if _, e := a.SubmitChat(ctx, bad); e == nil {
			t.Fatal("缺项仍签收", missing)
		}
	}
	job, e := a.SubmitChat(ctx, c)
	if e != nil || job.State != "queued" {
		t.Fatal("未签收正式批准", e)
	}
	if prior, e := a.SubmitChat(ctx, c); e != nil || prior != job {
		t.Fatal("重交产生新尝试", e)
	}
	return job
}

func TestLiveChatResumesWithoutSending(t *testing.T) {
	const q = "蓝线里，甲为地铁，乙为步行。请回复收到"
	const first = "收到，这是蓝色路线。"
	const follow = "乙是什么？"
	root := t.TempDir()
	ctx := t.Context()
	a, count := liveApp(t, root, first, []string{q})
	enableService(t, a)
	id := startSession(t, a, "live")
	job := liveTurn(t, a, id, policy.Ask, q)
	count(0)
	if err := a.runChats(ctx); err != nil {
		t.Fatal(err)
	}
	view := trialTurns(t, a, id, 1)
	if view.Turns[0].Answer != first || view.Usage.Simulation || view.Usage.All.Total.Known != "120" {
		t.Fatal("正式记录答复、用量或模式不符", view.Turns[0].Task.State)
	}
	count(1)
	a.Stop()
	closeApp(t, a)
	b, second := liveApp(t, root, "乙为步行。", []string{q, first, follow})
	defer closeApp(t, b)
	defer b.Stop()
	if e := b.runChats(ctx); e != nil {
		t.Fatal(e)
	}
	if trialTurns(t, b, id, 1).Turns[0].Answer != first {
		t.Fatal("无密钥时无法重开原回答")
	}
	enableService(t, b)
	liveTurn(t, b, id, policy.Ask, follow, job.ID)
	second(0)
	if e := b.runChats(ctx); e != nil {
		t.Fatal(e)
	}
	turns := trialTurns(t, b, id, 2)
	jobs, e := b.ListChatJobs(ctx)
	if e != nil || turns.Turns[1].Answer != "乙为步行。" || jobs.Overall.Total.Known != "240" || jobs.Questions.Simulation || jobs.Intent.Simulation || jobs.Simulation {
		t.Fatal("真实模式的会话用量与原尝试不符", e)
	}
	second(1)
}

func TestLiveIntentKeepsTargetLocal(t *testing.T) {
	const text = "麻烦把刚查到的那条短码换成 pgdb"
	a, count := liveApp(t, t.TempDir(), `{"action":"code","value":"pgdb"}`, []string{text})
	defer closeApp(t, a)
	defer a.Stop()
	enableService(t, a)
	id := startSession(t, a, "live")
	rows := syntheticRows()
	rows[1].Text, rows[1].Code = "知年评估", "znpg"
	saveRows(t, a, IMERef{}, rows)
	ref := allowVersion(t, a, 1)
	rows = openVersion(t, a, ref).Rows
	target := askDictionary(t, a, id, "查短码 znpg").Entries[0].Ref
	job := liveTurn(t, a, id, policy.Understand, text)
	count(0)
	ctx := t.Context()
	if err := a.runChats(ctx); err != nil {
		t.Fatal(err)
	}
	v, e := a.QueryDictionary(ctx, DictionaryQuestion{Session: id, Intake: dictionaryIntake(t, a, id), Hint: job.ID, Focus: target})
	if e != nil || v.Change.Code != "pgdb" || len(v.Entries) != 1 || v.Entries[0].Row != rows[1] || a.ConfirmDelivery(ctx, v) != nil {
		t.Fatal("未按本机唯一目标核对", e)
	}
	edit := editView(t, a, startEdit(t, a, v, target))
	if current, e := a.ListIME(ctx); e != nil || current.Revision != 1 {
		t.Fatal("确认前产生新版")
	}
	saved := commitRows(t, a, editSave(t, a, edit))
	if saved.Version != 2 || askDictionary(t, a, id, "查短码 pgdb").Status != "unreadable" {
		t.Fatal("保存与读取没有分开")
	}
	rows[1].Code = "pgdb"
	if actual := openVersion(t, a, allowVersion(t, a, 2)); !slices.Equal(actual.Rows, rows) {
		t.Fatal("改码以外的内容有变动")
	}
	if got := askDictionary(t, a, id, "查短码 pgdb"); got.Version != 2 || len(got.Entries) != 1 || got.Entries[0].Row != rows[1] {
		t.Fatal("两页读取的版本不符")
	}
	if ids, e := a.data.SnapshotIDs("ime-exports"); e != nil || len(ids) != 0 {
		t.Fatal("改码连带导出")
	}
	count(1)
}

func TestLiveWordReview(t *testing.T) {
	const body = `[{"ref":"s1","field":"title","text":"重庆银行接口联调"},{"ref":"s2","field":"tag","text":"PostgreSQL"}]`
	root := t.TempDir()
	a, count := liveApp(t, root, trialObject, []string{body})
	defer closeApp(t, a)
	defer a.Stop()
	ctx := t.Context()
	enableService(t, a)
	f := attachDictionaryNote(t, a, root, "", t.TempDir(), dictionaryNote)
	selected := f.choose(t)
	v, e := a.PreviewModel(ctx, selected)
	if e != nil || v.Recipient.Mode != "live" || v.Offline || v.Simulation || a.ConfirmDelivery(ctx, v) != nil {
		t.Fatal("正式前置核对失败", e)
	}
	cmd := modelDecision(t, a, selected, v)
	cmd.Simulation = false
	c := ModelSubmission{ModelApproval: cmd, Dispatch: true, Stage: true, Charge: true}
	for _, bad := range []ModelSubmission{{ModelApproval: cmd, Dispatch: true, Stage: true}, {ModelApproval: cmd, Dispatch: true, Charge: true}, {ModelApproval: cmd, Stage: true, Charge: true}} {
		if _, e := a.SubmitModel(ctx, bad); e == nil {
			t.Fatal("未完整批准仍签收")
		}
	}
	j, e := a.SubmitModel(ctx, c)
	if e != nil || j.State != "queued" {
		t.Fatal("未签收正式笔记请求", e)
	}
	count(0)
	if e := a.runModels(ctx); e != nil {
		t.Fatal(e)
	}
	jobs, e := a.ListModelJobs(ctx)
	if e != nil || len(jobs.Jobs) != 1 || jobs.Simulation || jobs.Usage.Simulation || jobs.Usage.All.Total.Known != "120" || jobs.Jobs[0].State != "waiting_review" {
		t.Fatal("正式笔记记录、任务或用量不符", e)
	}
	count(1)
	q := ModelReview{Job: j.ID, Against: f.base}
	pending, e := a.ModelCandidates(ctx, q)
	if e != nil || pending.Mode != "live" || pending.Saved || pending.StagedUntil <= 0 || len(pending.Items) > 0 {
		t.Fatal("没有独立的正式结果或提前显示内容", e)
	}
	permit := IMEResultPermit{Decision: imeDecision(t, a), ID: pending.ID, IMEInput: pending.IMEInput}
	wrong := permit
	wrong.Mode = "offline"
	if _, e := a.SaveIMEResult(ctx, wrong); e == nil {
		t.Fatal("离线许可保存正式建议")
	}
	if _, e := a.SaveIMEResult(ctx, permit); e != nil {
		t.Fatal(e)
	}
	checkCleared(t, root)
	locked, e := a.ModelCandidates(ctx, q)
	if e != nil || !locked.Saved || locked.Read != "" || len(locked.Items) > 0 {
		t.Fatal("保存代替了读取", e)
	}
	permit.Decision = imeDecision(t, a)
	if _, e := a.AllowIMEResult(ctx, permit); e != nil {
		t.Fatal(e)
	}
	review, e := a.ModelCandidates(ctx, q)
	if e != nil || len(review.Items) != 2 || review.Items[0].Source != "重庆银行接口联调" || review.Items[1].Source != "PostgreSQL" || a.ConfirmDelivery(ctx, review) != nil {
		t.Fatal("没有追溯到原建议出处", e)
	}
	if now, e := a.ListIME(ctx); e != nil || now.Revision != 1 {
		t.Fatal("审阅改动词表")
	}
	count(1)
}
