package app

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/chat"
)

// 前端只能给出可能的指向。遇到有歧义的改码原句，即使带了有效引用也不能交付目标或改值。
func TestLocalCodeRechecksQuestionAndFocus(t *testing.T) {
	a := chatDemo(t, t.TempDir())
	ctx := t.Context()
	id := setupChat(t, a)
	saveRows(t, a, IMERef{}, syntheticRows())
	base := allowVersion(t, a, 1)
	found := askDictionary(t, a, id, "查短码 zncs")
	ref := found.Entries[0].Ref
	if v := askDictionary(t, a, id, explicitCode); v.Status != "clarify" || v.Change != (chat.Change{}) {
		t.Fatal("缺少指向时不得借用之前的查询")
	}
	for _, text := range []string{"短码请把第二条改成 pgdb", "把它的短码改成 pgdb 或者 abcd"} {
		v := followDictionary(t, a, id, ref, text)
		if v.Status != "clarify" || v.Change != (chat.Change{}) || len(v.Entries)+len(v.Candidates) != 0 || v.plan.focus != "" {
			t.Fatal("澄清仍携带了指向或拟改项")
		}
	}
	v := followDictionary(t, a, id, ref, explicitCode)
	if v.Action != "focus" || v.Change.Code != "pgdb" || len(v.Entries) != 1 || v.Entries[0].Code != "zncs" {
		t.Fatal("明确的改码原句没有定位到原词条")
	}
	if _, err := a.QueryDictionary(ctx, DictionaryQuestion{Session: id, Intake: dictionaryIntake(t, a, id), Focus: ref, Text: "把希望的短码改成 pgdb"}); err == nil {
		t.Fatal("点名其他词条时借用了先前指向")
	}
	revokeIME(t, a, base.Read)
	allowVersion(t, a, 1)
	if _, err := a.QueryDictionary(ctx, DictionaryQuestion{Session: id, Intake: dictionaryIntake(t, a, id), Focus: ref, Text: explicitCode}); err == nil {
		t.Fatal("撤权重授后仍能沿用原引用")
	}
	if panel, err := a.ListChatJobs(ctx); err != nil || len(panel.Jobs) != 0 || panel.Overall.Count != 0 {
		t.Fatal("本机核对产生了模型任务或用量", err)
	}
}

func followDictionary(t *testing.T, a *App, id, ref, text string) DictionaryView {
	t.Helper()
	ctx := t.Context()
	v, e := a.QueryDictionary(ctx, DictionaryQuestion{Session: id, Text: text, Focus: ref, Intake: dictionaryIntake(t, a, id)})
	if e != nil || a.ConfirmDelivery(ctx, v) != nil {
		t.Fatal("无法追问本条", e)
	}
	return v
}

func TestDictionaryContinueSuggestion(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	id := dictionaryChat(t, a)
	other := dictionaryChat(t, a)
	_, rows := chosenTrial(t, f, "sample")
	commitRows(t, a, acceptRows(t, a, f.base, rows))
	allowVersion(t, a, 2)
	const sentence = "把它的短码改成 pgsql，加进词典。"
	if got := askDictionary(t, a, id, sentence); got.Status != "clarify" || len(got.Candidates) != 0 || got.Change.Action != "" {
		t.Fatal("无目标不改词典")
	}
	first := askDictionary(t, a, id, "有没有 PostgreSQL？上次为什么没采用？")
	q := followDictionary(t, a, id, first.Candidates[0].Ref, sentence)
	if q.Change.Action != "code" || q.Change.Code != "pgsql" || q.Candidates[0].Review == "" {
		t.Fatal("未预填单条修改或没有候选审阅依据")
	}
	_, raw, _ := strings.Cut(q.Check, ".")
	check, e := base64.RawURLEncoding.DecodeString(raw)
	if e != nil || strings.Contains(string(check), "pgsql") {
		t.Fatal("查询凭据不能包含原句或修改值")
	}
	if restored, e := a.ReadDictionary(ctx, id, q.Check); e != nil || restored.Change.Code != "" || len(restored.Candidates) != 1 {
		t.Fatal("复核只重读事实", e)
	}
	resume := DictionaryReview{Session: id, Review: q.Candidates[0].Review, Choice: "resume", RequestKey: strings.Repeat("a", 32)}
	if _, e = a.ReviewDictionary(ctx, resume); e == nil {
		t.Fatal("不能复用原暂缓命令的键")
	}
	resume.RequestKey = strings.Repeat("c", 32)
	bad := resume
	bad.Session = other
	if _, e = a.ReviewDictionary(ctx, bad); e == nil {
		t.Fatal("不得跨会话借用审阅身份")
	}
	bad = resume
	bad.Review += "x"
	if _, e = a.ReviewDictionary(ctx, bad); e == nil {
		t.Fatal("篡改复核依据后仍可提交")
	}
	r, e := a.ReviewDictionary(ctx, resume)
	if e != nil || r.Ref == "" || r.Ref == q.Candidates[0].Ref {
		t.Fatal("应明确恢复待审并取得新的对象引用", e)
	}
	if again, e := a.ReviewDictionary(ctx, resume); e != nil || again != r {
		t.Fatal("重交恢复命令应取回原决定", e)
	}
	if a.ConfirmDelivery(ctx, q) == nil {
		t.Fatal("审阅修订改变后仍显示原状态")
	}
	got := followDictionary(t, a, id, r.Ref, sentence)
	if got.Candidates[0].State != "pending" || got.Change.Code != "pgsql" {
		t.Fatal("应为原候选待审")
	}
	bad = resume
	bad.Choice = "reject"
	if _, e = a.ReviewDictionary(ctx, bad); e == nil {
		t.Fatal("同键改参")
	}
	bad.Review = got.Candidates[0].Review
	bad.RequestKey = strings.Repeat("b", 32)
	if _, e = a.ReviewDictionary(ctx, bad); e != nil {
		t.Fatal(e)
	}
	rejected := askDictionary(t, a, id, "查看拒绝")
	if len(rejected.Candidates) != 1 || rejected.Candidates[0].State != "rejected" {
		t.Fatal("拒绝应反映在同一审阅日志中")
	}
	h, e := a.ListIME(ctx)
	if e != nil || h.Revision != 2 {
		t.Fatal("恢复与拒绝不能保存版本")
	}
}

func TestDictionaryReviewReceiptAfterRestart(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data, target, vault := t.TempDir(), t.TempDir(), t.TempDir()
	a := openExportApp(t, data, target)
	f := attachDictionaryNote(t, a, data, target, vault, dictionaryNote)
	id := dictionaryChat(t, a)
	sample, _ := chosenTrial(t, f, "sample")
	got := askDictionary(t, a, id, "查看暂缓")
	c := DictionaryReview{Session: id, Review: got.Candidates[0].Review, Choice: "resume", RequestKey: strings.Repeat("f", 32)}
	saved, err := a.ReviewDictionary(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	a.Stop()
	closeApp(t, a)
	a = reopenIME(t, data, target)
	a.imeDemo = true
	// 不打开原笔记目录也应只查到回执，不能取可用的新引用。
	again, err := a.ReviewDictionary(t.Context(), c)
	if err != nil || again.IMEReviewed != saved.IMEReviewed || again.Ref != "" {
		t.Fatal("重启须只查审阅回执", err)
	}
	changed := c
	changed.Choice = "reject"
	if _, err := a.ReviewDictionary(t.Context(), changed); err == nil {
		t.Fatal("重启后同键改参")
	}
	revokeIME(t, a, sample.Read)
	if _, err := a.ReviewDictionary(t.Context(), c); err == nil {
		t.Fatal("结果撤权后不可再查")
	}
}
