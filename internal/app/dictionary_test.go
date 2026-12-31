package app

import (
	"errors"
	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/policy"
	"os"
	"path/filepath"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/ime"
)

// 每份合成词典另开无模型设置的会话。只准本次接收、保存和阅读。
func dictionaryChat(t *testing.T, a *App) string {
	t.Helper()
	a.imeDemo = true
	ctx := t.Context()
	id, err := a.NewChat(ctx, imeDecision(t, a))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.AllowChatRead(ctx, ChatRead{Decision: imeDecision(t, a), Session: id}); err != nil {
		t.Fatal(err)
	}
	return id
}
func askDictionary(t *testing.T, a *App, id, text string) DictionaryView {
	t.Helper()
	ctx := t.Context()
	v, err := a.QueryDictionary(ctx, DictionaryQuestion{Session: id, Intake: dictionaryIntake(t, a, id), Text: text})
	if err != nil {
		t.Fatal("本机查询失败", err)
	}
	if err := a.ConfirmDelivery(ctx, v); err != nil {
		t.Fatal("无法复核查询", err)
	}
	return v
}
func TestDictionaryQueryCurrentReadableEvidence(t *testing.T) {
	ctx := t.Context()
	f := noteFixture(t)
	a := f.a
	id := dictionaryChat(t, a)
	_, rows := chosenTrial(t, f, "sample")
	first := askDictionary(t, a, id, "有没有 PostgreSQL？上次为什么没采用？")
	if first.Version != 1 || len(first.Entries) != 0 || len(first.Candidates) != 1 || first.Candidates[0].State != "held" || first.Candidates[0].Text != "PostgreSQL" {
		t.Fatal("从未采用的批次也应能重读暂缓项")
	}
	commitRows(t, a, acceptRows(t, a, f.base, rows))
	if a.ConfirmDelivery(ctx, first) == nil {
		t.Fatal("过期页不能继续展示")
	}
	locked := askDictionary(t, a, id, "我的词典现在怎么样？")
	if locked.Status != "unreadable" || locked.Version != 2 || locked.Counts != nil {
		t.Fatal("不得退回第一版")
	}
	ensureOmitted(t, locked, "重庆", "PostgreSQL", "知年评估")
	second := allowVersion(t, a, 2)
	_, publish := exportOffer(t, a, exportQuery(t, a, second, "first", ""))
	job := finishExport(t, a, publish)
	v := askDictionary(t, a, id, "我的词典现在怎么样？")
	if v.Status != "ok" || v.Version != 2 || v.Counts == nil || v.Counts.Words != 1 || v.Counts.Phrases != 1 || v.Counts.Held != 1 || v.Counts.Adopted != 1 || v.LastExport != 2 || v.ExportJob != job.ID || v.Partial {
		t.Fatal("概况与已存版本、采用或导出回执不符")
	}
	ensureOmitted(t, v, "重庆", "PostgreSQL", "知年评估", "内部样本")
	for _, s := range []string{"查找 重庆银行", "按拼音查 chong qing yin hang", "查找 chongqingyinhang", "查短码 znpg"} {
		found := askDictionary(t, a, id, s)
		if len(found.Entries) != 1 {
			t.Fatal("词面、拼音和短码均应支持查询")
		}
	}
	q := askDictionary(t, a, id, "有没有 PostgreSQL？上次为什么没采用？")
	if len(q.Candidates) != 1 || len(q.Entries) != 0 || q.Candidates[0].Against != 1 || len(q.Candidates[0].Relations) == 0 || q.Candidates[0].Relations[0].Text != "知年评估" || q.Candidates[0].Relations[0].Reason != "shortcut" || q.Candidates[0].Ref == "" {
		t.Fatal("需对照原版列出可证实的冲突")
	}
	ensureOmitted(t, q, "正文标题", "内部样本", "合成编号", "已部署")
	row := askDictionary(t, a, id, "按拼音查 chong qing yin hang")
	if len(row.Entries) != 1 || row.Entries[0].Trace == nil {
		t.Fatal("未查到采用行")
	}
	follow, err := a.QueryDictionary(ctx, DictionaryQuestion{Session: id, Intake: dictionaryIntake(t, a, id), Text: "它的出处", Focus: row.Entries[0].Ref})
	if err != nil || len(follow.Entries) != 1 || follow.Entries[0].Trace == nil || len(follow.Candidates) != 0 {
		t.Fatal("已收录行的追问只返回原行和出处", err)
	}
	diff := askDictionary(t, a, id, "比较第 1 版和第 2 版")
	if diff.Difference == nil || len(diff.Difference.Added) != 1 || len(diff.Difference.Unchanged) != 1 {
		t.Fatal("复用按行比较")
	}
	if summary, err := a.ListChatJobs(ctx); err != nil || summary.Overall.Count != 0 || len(summary.Jobs) != 0 {
		t.Fatal("本机查询调用了模型", err)
	}
	prior := askDictionary(t, a, id, "查找 PostgreSQL")
	if err := os.WriteFile(f.file, []byte(dictionaryNote+"变更"), 0600); err != nil {
		t.Fatal(err)
	}
	if a.ConfirmDelivery(ctx, prior) == nil {
		t.Fatal("原件变更后交付迟到查询")
	}
	changed, err := a.QueryDictionary(ctx, DictionaryQuestion{Session: id, Intake: dictionaryIntake(t, a, id), Text: "查找 PostgreSQL"})
	if err == nil && changed.Status != "restricted" {
		t.Fatal("来源失效不能返回完整结果")
	}
	ensureOmitted(t, changed, "重庆", "PostgreSQL", "知年评估")
}

func TestDictionaryEmptyRevokedAndMultiple(t *testing.T) {
	a := chatDemo(t, t.TempDir())
	id := dictionaryChat(t, a)
	none := askDictionary(t, a, id, "查看词典")
	if none.Status != "absent" || none.Version != 0 {
		t.Fatal("未建词典")
	}
	saveRows(t, a, IMERef{}, []ime.Row{})
	ref := allowVersion(t, a, 1)
	empty := askDictionary(t, a, id, "我的词典现在怎么样？")
	if empty.Status != "ok" || empty.Counts == nil || empty.Counts.Words != 0 {
		t.Fatal("空表不能当成未建词典")
	}
	rows := syntheticRows()
	rows = append(rows, ime.Row{Kind: rows[0].Kind, Text: rows[0].Text, Code: rows[0].Code, ID: "ff00ff00ff00ff00ff00ff00ff00ff00"})
	saveRows(t, a, ref, rows)
	curr := allowVersion(t, a, 2)
	v := askDictionary(t, a, id, "查找 "+rows[0].Text)
	if len(v.Entries) < 2 || v.Entries[0].Ref == v.Entries[1].Ref || v.Counts.ExcludedWords+v.Counts.ExcludedPhrases == 0 {
		t.Fatal("同文条目和排除行需分别识别")
	}
	if missing := askDictionary(t, a, id, "查找 不存在的词"); missing.Status != "no_match" || len(missing.Entries) != 0 {
		t.Fatal("没找到必须明确")
	}
	intake := dictionaryIntake(t, a, id)
	snapshot, err := a.QueryDictionary(t.Context(), DictionaryQuestion{Session: id, Intake: intake, Text: "列出所有词条"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Revoke(t.Context(), RevokeCommand{Decision: imeDecision(t, a), Grant: curr.Read}); err != nil {
		t.Fatal(err)
	}
	if a.ConfirmDelivery(t.Context(), snapshot) == nil {
		t.Fatal("撤权后仍交付")
	}
	if _, err = a.QueryDictionary(t.Context(), DictionaryQuestion{Session: id, Intake: intake, Text: "再读"}); !errors.Is(err, ErrDenied) {
		t.Fatal("接收许可不应复用", err)
	}
}

func TestDictionaryReadAgainOnlySameSessionAndEvidence(t *testing.T) {
	a := chatDemo(t, t.TempDir())
	ctx := t.Context()
	id := dictionaryChat(t, a)
	other := dictionaryChat(t, a)
	saveRows(t, a, IMERef{}, syntheticRows())
	current := allowVersion(t, a, 1)
	first := askDictionary(t, a, id, "查找 知年")
	refreshed, err := a.ReadDictionary(ctx, id, first.Check)
	if err != nil || len(refreshed.Entries) != 1 || refreshed.Entries[0].Text != "知年" || a.ConfirmDelivery(ctx, refreshed) != nil {
		t.Fatal("只用查询凭据重读", err)
	}
	if _, err = a.ReadDictionary(ctx, other, first.Check); err == nil {
		t.Fatal("不能跨会话借用查询")
	}
	if _, err = a.ReadDictionary(ctx, id, first.Check+"a"); err == nil {
		t.Fatal("不可伪造条件")
	}
	if _, err = a.Revoke(ctx, RevokeCommand{Decision: imeDecision(t, a), Grant: current.Read}); err != nil {
		t.Fatal(err)
	}
	if _, err = a.ReadDictionary(ctx, id, first.Check); err == nil {
		t.Fatal("撤权后重复使用旧凭据")
	}
}

func TestDictionaryFocusOnlyForCurrentEvidence(t *testing.T) {
	f := noteFixture(t)
	a := f.a
	id := dictionaryChat(t, a)
	other := dictionaryChat(t, a)
	q := sampleChoice(f.choose(t), f.base)
	saved := preparedReview(t, a, q)
	first := askDictionary(t, a, id, "查找 PostgreSQL")
	if len(first.Candidates) != 1 {
		t.Fatal("应只匹配一条")
	}
	ref := first.Candidates[0].Ref
	ask := func(session, focus string) (DictionaryView, error) {
		return a.QueryDictionary(t.Context(), DictionaryQuestion{Session: session, Intake: dictionaryIntake(t, a, session), Focus: focus, Text: "上次为什么没采用？"})
	}
	if v, err := ask(id, ref); err != nil || len(v.Candidates) != 1 || v.Candidates[0].Text != "PostgreSQL" {
		t.Fatal("只应返回指明的建议", err)
	}
	for _, x := range []struct{ s, k string }{{id, ""}, {other, ref}, {id, first.Candidates[0].Batch}} {
		if v, err := ask(x.s, x.k); err == nil && (v.Status != "clarify" || len(v.Candidates) > 0) {
			t.Fatal("无明确有效对象时须澄清")
		}
	}
	if _, err := a.ReviewIME(t.Context(), reviewCmd(saved, 2, "hold", "c")); err != nil {
		t.Fatal(err)
	}
	if v, err := ask(id, ref); err == nil && len(v.Candidates) > 0 {
		t.Fatal("旧决定修订不能重用指代")
	}
}

func TestDictionaryOriginalVersionAfterRenewal(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	id := dictionaryChat(t, a)
	q := sampleChoice(f.choose(t), f.base)
	v := preparedReview(t, a, q)
	saveRows(t, a, f.base, []ime.Row{})
	allowVersion(t, a, 2)
	check := func() {
		found := askDictionary(t, a, id, "查找 PostgreSQL")
		if len(found.Candidates) != 1 || found.Candidates[0].Against != 1 || len(found.Candidates[0].Relations) == 0 {
			t.Fatal("原批的比较时间不得变成最新授权时间")
		}
	}
	check()
	for i := 0; i < 2; i++ {
		revokeIME(t, a, v.Store)
		if i == 1 {
			revokeIME(t, a, q.Selection.Fields[0].Grant)
			g, err := a.AllowIMEField(ctx, IMEFieldPermit{Decision: imeDecision(t, a), IMENote: q.Selection.IMENote, Field: q.Selection.Fields[0].ID})
			if err != nil {
				t.Fatal(err)
			}
			q.Selection.Fields[0].Grant = g.ID
		}
		renewed, err := a.SaveIMEResult(ctx, IMEResultPermit{IMEInput: q.IMEInput, Decision: imeDecision(t, a), ID: v.ID})
		if err != nil {
			t.Fatal(err)
		}
		v.Store = renewed.ID
		check()
	}
}

func TestDictionaryUnavailableHistoricalComparisonAndStates(t *testing.T) {
	f := noteFixture(t)
	a := f.a
	id := dictionaryChat(t, a)
	v := preparedReview(t, a, sampleChoice(f.choose(t), f.base))
	if _, err := a.ReviewIME(t.Context(), reviewCmd(v, 2, "hold", "a")); err != nil {
		t.Fatal(err)
	}
	saveRows(t, a, f.base, []ime.Row{})
	allowVersion(t, a, 2)
	revokeIME(t, a, f.base.Read)
	conflicts := askDictionary(t, a, id, "查看冲突")
	if !conflicts.Partial {
		t.Fatal("失去原对照读权后未标记范围")
	}
	ensureOmitted(t, conflicts, "知年评估")
	for text, want := range map[string]string{"查看暂缓": "held", "查看待审": "pending", "查看拒绝": ""} {
		got := askDictionary(t, a, id, text)
		if want == "" && len(got.Candidates) > 0 || want != "" && (len(got.Candidates) != 1 || got.Candidates[0].State != want) {
			t.Fatal("筛选混入无关状态")
		}
	}
}

func TestDictionaryLookupKeepsExistingPreview(t *testing.T) {
	f := noteFixture(t)
	a := f.a
	id := dictionaryChat(t, a)
	rows := handRows(openVersion(t, a, f.base).Rows)
	rows[0].Code = "znpgx"
	cmd := acceptRows(t, a, f.base, rows)
	askDictionary(t, a, id, "查看词典")
	commitRows(t, a, cmd)
}

func TestDictionaryBatchIsolationAndRestart(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data, target, vault := t.TempDir(), t.TempDir(), t.TempDir()
	a := openExportApp(t, data, target)
	f := attachDictionaryNote(t, a, data, target, vault, dictionaryNote)
	id := dictionaryChat(t, a)
	v, _ := chosenTrial(t, f, "sample")
	old := askDictionary(t, a, id, "查找 PostgreSQL")
	a.Stop()
	closeApp(t, a)
	a = reopenIME(t, f.data, f.target)
	if _, err := a.data.OpenVault(vault); err != nil {
		t.Fatal(err)
	}
	a.imeDemo = true
	if _, e := a.ReadDictionary(t.Context(), id, old.Check); e == nil {
		t.Fatal("重启后旧查询失效")
	}
	if _, e := a.QueryDictionary(t.Context(), DictionaryQuestion{Session: id, Intake: dictionaryIntake(t, a, id), Text: "它的出处", Focus: old.Candidates[0].Ref}); e == nil {
		t.Fatal("不能沿用旧引用")
	}
	if got := askDictionary(t, a, id, "查找 PostgreSQL"); len(got.Candidates) != 1 || got.Candidates[0].State != "held" {
		t.Fatal("重启未恢复原记录")
	}
	for _, dir := range []string{filepath.Join(f.data, "private", "ime-links"), filepath.Join(f.data, "private", "results", "word-"+v.ID)} {
		if err := os.Rename(dir, dir+"-old"); err != nil {
			t.Fatal(err)
		}
		got := askDictionary(t, a, id, "查找 知年评估")
		if !got.Partial || len(got.Entries) != 1 || len(got.Candidates) != 0 {
			t.Fatal("单批无法核实仍须交付可独立核实的手填词")
		}
		if err := os.Rename(dir+"-old", dir); err != nil {
			t.Fatal(err)
		}
	}
}
func TestDictionaryHintNeedsReadableTurn(t *testing.T) {
	dir := t.TempDir()
	a := chatDemo(t, dir)
	id := setupChat(t, a)
	ctx := t.Context()
	q := ChatQuery{Intake: chatIntake(t, a, id), Session: id, Step: policy.Understand, Input: chat.Input{Question: "查找 知年"}}
	p, err := a.PreviewChat(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	job, err := a.SubmitChat(ctx, ChatSubmission{ChatQuery: q, Decision: imeDecision(t, a), Scope: p.Scope, Ticket: p.Ticket, Dispatch: true})
	if err != nil || a.runChats(ctx) != nil {
		t.Fatal("未得到意图建议", err)
	}
	got, err := a.QueryDictionary(ctx, DictionaryQuestion{Session: id, Intake: dictionaryIntake(t, a, id), Hint: job.ID})
	if err != nil || got.Action != "find" || a.ConfirmDelivery(ctx, got) != nil {
		t.Fatal("无法核实原建议", err)
	}
	if err = os.Rename(filepath.Join(dir, "private", "chat-jobs", job.ID), filepath.Join(dir, "detached")); err != nil {
		t.Fatal(err)
	}
	if a.ConfirmDelivery(ctx, got) == nil {
		t.Fatal("依据丢失后不再展示")
	}
	if _, err = a.ReadDictionary(ctx, id, got.Check); err == nil {
		t.Fatal("不再复用过期建议")
	}
}

func dictionaryIntake(t *testing.T, a *App, id string) string {
	t.Helper()
	h, err := a.policy.Head()
	if err != nil {
		t.Fatal(err)
	}
	key, err := a.AllowDictionaryInput(t.Context(), DictionaryAccess{Head: h, Session: id})
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestDictionaryInputOnlyForLocalLookup(t *testing.T) {
	a := chatDemo(t, t.TempDir())
	ctx := t.Context()
	id := dictionaryChat(t, a)
	other := dictionaryChat(t, a)
	token := dictionaryIntake(t, a, id)
	if a.BeginChatBody(ctx, id, token, "") == nil {
		t.Fatal("本机查询许可不能当成问答")
	}
	for _, q := range []DictionaryQuestion{{Session: other, Intake: token}, {Session: id, Intake: "unknown"}} {
		called := false
		if _, e := a.ReceiveDictionary(ctx, q.Session, q.Intake, func() (DictionaryQuestion, error) { called = true; return q, nil }); e == nil || called {
			t.Fatal("不能提前接收")
		}
	}
	if _, e := a.QueryDictionary(ctx, DictionaryQuestion{Session: id, Intake: token, Text: "查看词典"}); e != nil {
		t.Fatal(e)
	}
	if _, e := a.QueryDictionary(ctx, DictionaryQuestion{Session: id, Intake: token, Text: "查看词典"}); e == nil {
		t.Fatal("重复接收")
	}
	notLocal := chatIntake(t, a, id)
	if _, e := a.QueryDictionary(ctx, DictionaryQuestion{Session: id, Intake: notLocal, Text: "查看词典"}); e == nil {
		t.Fatal("原句预览不能换用途")
	}
}
