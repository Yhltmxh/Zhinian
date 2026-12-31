package app

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/ime"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 故意给出另一读音与已有短码。测试中由人核实，两个建议的原始值都须保留。
const trialObject = `{"candidates":[{"ref":"s1","kind":"word","text":"重庆银行","code":"zhong qing yin xing"},{"ref":"s2","kind":"phrase","text":"PostgreSQL","code":"znpg"}]}`

type noteTrial struct {
	noteCase
	replies   *trialReplies
	wire      *model.Trial
	selection IMEMaterials
}

func trialNoteCase(t *testing.T, answer string) noteTrial {
	t.Helper()
	f := noteFixture(t)
	s := &trialReplies{answers: []string{answer}}
	a, wire := isolatedApp(t, f.a.data, s)
	t.Cleanup(a.Stop)
	f.a = a
	if _, err := a.SetModelSettings(t.Context(), deepChange()); err != nil {
		t.Fatal(err)
	}
	enableTestKeys(t, a)
	return noteTrial{f, s, wire, f.choose(t)}
}

func (f noteTrial) preview(t *testing.T) ModelSubmission {
	t.Helper()
	ctx, a := t.Context(), f.a
	v, err := a.PreviewModel(ctx, f.selection)
	if err != nil || v.Simulation || !v.Offline || v.Template.Version != "2" || v.Recipient.Mode != "isolated" || !v.Recipient.Override || a.ConfirmDelivery(ctx, v) != nil {
		t.Fatal("没有独立的本机词条预览", err)
	}
	ensureOmitted(t, v, "内部样本", "正文", "别名", "知年评估", "合成编号", f.note.Note, f.note.Read, "ZHINIAN-OFFLINE-")
	cmd := modelDecision(t, a, f.selection, v)
	cmd.Simulation = false
	return ModelSubmission{ModelApproval: cmd, Dispatch: v.Existing == "", Stage: v.Existing == "", Retry: v.Retry, Reuse: v.Existing}
}

func (f noteTrial) queue(t *testing.T) (ModelJob, ModelSubmission) {
	t.Helper()
	a, ctx := f.a, t.Context()
	c := f.preview(t)
	for _, field := range []string{"dispatch", "stage", "mode", "scope"} {
		bad := c
		switch field {
		case "dispatch":
			bad.Dispatch = false
		case "stage":
			bad.Stage = false
		case "mode":
			bad.Simulation = true
		case "scope":
			bad.Scope = strings.Repeat("a", 64)
		}
		if _, err := a.SubmitModel(ctx, bad); err == nil {
			t.Fatal("批准缺项或错配仍签收", field)
		}
	}
	j := submitted(t, a, c)
	if got, err := a.SubmitModel(ctx, c); err != nil || got != j {
		t.Fatal("重交没有查回本批", err)
	}
	f.replies.check(t, f.wire, 0)
	return j, c
}

func (f noteTrial) receive(t *testing.T) (ModelJob, ModelSubmission) {
	t.Helper()
	j, c := f.queue(t)
	if err := f.a.runModels(t.Context()); err != nil {
		t.Fatal("后台离线处理失败", err)
	}
	v := jobsPanel(t, f.a)
	if v.Gap || len(v.Jobs) != 1 || v.Jobs[0].ID != j.ID || v.Usage.All.Count != 1 || v.Usage.All.Total.Known != "150" || v.Usage.All.Input.Known != "120" || v.Usage.All.Output.Known != "30" {
		t.Fatal("任务与回执不符")
	}
	raw := f.replies.check(t, f.wire, 1)[0]
	for _, bad := range []string{"内部样本", "正文", "别名", "知年评估", "znpg", "合成编号", j.ID, j.Approval, f.note.Note, f.note.Read, "ZHINIAN-OFFLINE-"} {
		if strings.Contains(raw, bad) {
			t.Fatal("发送了选区以外的内容")
		}
	}
	return v.Jobs[0], c
}

func (f noteTrial) pending(t *testing.T, j ModelJob) IMECandidates {
	t.Helper()
	a, ctx := f.a, t.Context()
	if j.State != "waiting_review" {
		t.Fatal("未等待单独保存", j.State)
	}
	q := ModelReview{Job: j.ID, Against: f.base}
	v, err := a.ModelCandidates(ctx, q)
	if err != nil || v.Task != j.ID || v.Mode != "offline" || v.Saved || v.Read != "" || v.StagedUntil <= 0 || v.Interrupted || len(v.Items) != 0 || v.ID == "" || a.ConfirmDelivery(ctx, v) != nil {
		t.Fatal("等待授权时泄露候选或无法接手", err)
	}
	ensureOmitted(t, v, "重庆", "PostgreSQL", "znpg", "正文", "NEVER_KEEP_TRACE", "内部样本")
	if ids, err := a.data.SnapshotIDs("results"); err != nil || len(ids) != 0 {
		t.Fatal("未经独立批准已正式保存")
	}
	if _, err := a.AllowIMEResult(ctx, IMEResultPermit{Decision: imeDecision(t, a), ID: v.ID, IMEInput: v.IMEInput}); err == nil {
		t.Fatal("未保存就能阅读")
	}
	return v
}

func (f noteTrial) authorize(t *testing.T, v IMECandidates) IMECandidates {
	t.Helper()
	a, ctx := f.a, t.Context()
	c := IMEResultPermit{Decision: imeDecision(t, a), ID: v.ID, IMEInput: v.IMEInput}
	saved, err := a.SaveIMEResult(ctx, c)
	if err != nil || saved.ID == "" || saved.Revoked {
		t.Fatal("无法独立保存本批", err)
	}
	if again, e := a.SaveIMEResult(ctx, c); e != nil || again != saved {
		t.Fatal("保存重放改变了回执", e)
	}
	if a.ConfirmDelivery(ctx, v) == nil {
		t.Fatal("保存后仍交付旧预览")
	}
	checkCleared(t, f.data)
	q := ModelReview{Job: v.Task, Against: f.base}
	locked, e := a.ModelCandidates(ctx, q)
	if e != nil || !locked.Saved || locked.StagedUntil != 0 || locked.Read != "" || locked.Store != saved.ID || len(locked.Items) != 0 || a.ConfirmDelivery(ctx, locked) != nil {
		t.Fatal("保存替代了读取", e)
	}
	ensureOmitted(t, locked, "重庆", "PostgreSQL", "znpg", "正文")
	c.Decision = imeDecision(t, a)
	read, err := a.AllowIMEResult(ctx, c)
	if err != nil || read.ID == saved.ID {
		t.Fatal("未能授权结果阅读", err)
	}
	if replay, e := a.AllowIMEResult(ctx, c); e != nil || replay != read {
		t.Fatal("阅读重放未返回原回执", e)
	}
	v, err = a.ModelCandidates(ctx, q)
	if err != nil || v.Read != read.ID || !v.Saved || v.Store != saved.ID || v.Items == nil || a.ConfirmDelivery(ctx, v) != nil {
		t.Fatal("不能重开已保存的原建议", err)
	}
	f.replies.check(t, f.wire, 1)
	return v
}

func TestIsolatedWordAuthorizationAndReuse(t *testing.T) {
	f := trialNoteCase(t, trialObject)
	a, ctx := f.a, t.Context()
	j, cmd := f.receive(t)
	v := f.pending(t, j)
	if v.StagedUntil != cmd.Ticket.Expires {
		t.Fatal("未按原暂存许可标明截止时刻")
	}
	changed := v
	changed.StagedUntil++
	if a.ConfirmDelivery(ctx, changed) == nil {
		t.Fatal("仍交付截止时刻改变的结果")
	}
	revokeIME(t, a, j.Approval)
	v = f.authorize(t, v)
	ensureOmitted(t, v, "stagedUntil")
	if len(v.Items) != 2 || v.Items[0].Text != "重庆银行" || v.Items[0].Original != "zhong qing yin xing" || v.Items[0].Source != "重庆银行接口联调" || v.Items[0].Polyphonic == "" || v.Items[1].Source != "PostgreSQL" || v.Items[1].Ticket != "" || len(v.Items[1].Relations) != 1 || v.Items[1].Relations[0].Reason != "shortcut" {
		t.Fatal("未展示实际建议、重码、多音字与出处")
	}
	if again, e := a.SubmitModel(ctx, cmd); e != nil || again != j {
		t.Fatal("重放导致重复签收", e)
	}
	reuse := f.preview(t)
	if reuse.Reuse != j.ID || reuse.Dispatch || reuse.Stage {
		t.Fatal("未复用原任务")
	}
	if old, err := a.SubmitModel(ctx, reuse); err != nil || old != j {
		t.Fatal("已保存建议无法在本地复用", err)
	}
	if err := a.runModels(ctx); err != nil {
		t.Fatal(err)
	}
	q := IMECandidateQuery{IMEInput: v.IMEInput, Against: f.base, Codes: []string{"chong qing yin hang", "pgsql"}}
	fixed, e := a.IMECandidates(ctx, q)
	if e != nil || len(fixed.Items) != 2 || fixed.Items[0].Original == fixed.Items[0].Code || fixed.Items[1].Original == fixed.Items[1].Code || fixed.Items[0].Ticket == "" || fixed.Items[1].Ticket == "" {
		t.Fatal("不能本机纠音、改码", e)
	}
	for _, other := range []*App{New(a.data), NewIMEDemo(a.data)} {
		if _, err := other.IMECandidates(ctx, q); err == nil {
			t.Fatal("跨模式复用建议")
		}
		if _, err := other.SubmitModel(ctx, cmd); err == nil {
			t.Fatal("跨模式复用签收")
		}
		if _, err := other.ModelCandidates(ctx, ModelReview{Job: j.ID, Against: f.base}); err == nil {
			t.Fatal("跨模式交付原任务")
		}
	}
	rows := append(handRows(openVersion(t, a, f.base).Rows), suggestedRow(t, fixed.Items[0], 2), suggestedRow(t, fixed.Items[1], 3))
	commitRows(t, a, acceptRows(t, a, f.base, rows))
	second := allowVersion(t, a, 2)
	fresh := openVersion(t, a, second)
	if len(fresh.Traces) != 2 || fresh.Traces[0].Code != "zhong qing yin xing" || fresh.Traces[1].Code != "znpg" || fresh.Rows[1].Code != "chong qing yin hang" || fresh.Rows[2].Code != "pgsql" {
		t.Fatal("人工修正丢失原建议或未写入")
	}
	q.Against, q.Codes = second, nil
	done, err := a.IMECandidates(ctx, q)
	if err != nil || len(done.Items) != 2 || done.Items[0].State != "adopted" || done.Items[1].State != "adopted" {
		t.Fatal("采用状态未回写", err)
	}
	publish := func(a *App, target string, r IMERef) [2]string {
		expectEmptyIME(t, target)
		_, cmd := exportOffer(t, a, exportQuery(t, a, r, "first", ""))
		j := finishExport(t, a, cmd)
		var files [2]string
		for i, name := range []string{"zhinian.dict.yaml", "zhinian_phrase.txt"} {
			b, e := os.ReadFile(filepath.Join(target, j.ID, name))
			if e != nil || len(b) == 0 {
				t.Fatal("缺少成品")
			}
			files[i] = string(b)
		}
		return files
	}
	assisted := publish(a, f.target, second)
	hand := noteFixture(t)
	direct := append(slices.Clone(openVersion(t, hand.a, hand.base).Rows),
		ime.Row{ID: strings.Repeat("a", 32), Kind: "word", Text: "重庆银行", Code: "chong qing yin hang", Selected: true},
		ime.Row{ID: strings.Repeat("b", 32), Kind: "phrase", Text: "PostgreSQL", Code: "pgsql", Selected: true})
	saveRows(t, hand.a, hand.base, direct)
	typed := publish(hand.a, hand.target, allowVersion(t, hand.a, 2))
	if typed != assisted || !strings.Contains(typed[0], "重庆银行\tchong qing yin hang\t100") || !strings.Contains(typed[1], "PostgreSQL\tpgsql\t1") {
		t.Fatal("两表与独立手填实例不一致")
	}
	if b, e := os.ReadFile(f.file); e != nil || string(b) != dictionaryNote {
		t.Fatal("主库被写入")
	}
	f.replies.check(t, f.wire, 1)
	revokeIME(t, a, policy.ResponseGrant(j.Approval))
	openVersion(t, a, second)
	t.Logf("独立手填对照通过，个人词 %d 字节，快捷短语 %d 字节", len(typed[0]), len(typed[1]))
}

func TestIsolatedWordReselectionInDictionary(t *testing.T) {
	f := trialNoteCase(t, trialObject)
	a, ctx := f.a, t.Context()
	j, _ := f.receive(t)
	v := f.authorize(t, f.pending(t, j))
	id := startSession(t, a, "isolated")
	const find = "有没有 PostgreSQL"
	first := askDictionary(t, a, id, find)
	if first.Partial || len(first.Candidates) != 1 || first.Candidates[0].State != "pending" {
		t.Fatal("初次未在同一词典读到待审候选")
	}
	field := f.selection.Fields[1]
	revokeIME(t, a, field.Grant)
	fresh, err := a.AllowIMEField(ctx, IMEFieldPermit{IMENote: f.note, Field: field.ID, Decision: imeDecision(t, a)})
	if err != nil {
		t.Fatal(err)
	}
	if got := askDictionary(t, a, id, find); !got.Partial || len(got.Candidates) != 0 {
		t.Fatal("未重选即自动沿用新的字段许可")
	}
	f.selection = v.IMEInput.clone().Selection
	f.selection.Fields[1].Grant = fresh.ID
	reuse := f.preview(t)
	if reuse.Reuse != j.ID || reuse.Dispatch || reuse.Stage {
		t.Fatal("重选没有识别同一份正式建议")
	}
	if current, e := a.SubmitModel(ctx, reuse); e != nil || current.ID != j.ID || current.Revision <= j.Revision {
		t.Fatal("未能重选并复用原任务", e)
	}
	q := ModelReview{Job: j.ID, Against: f.base}
	now, err := a.ModelCandidates(ctx, q)
	if err != nil || len(now.Items) != 2 || now.Selection.Fields[1].Grant != fresh.ID || now.ID != v.ID || now.Read != v.Read {
		t.Fatal("词表页没有按新许可读到原建议", err)
	}
	after := askDictionary(t, a, id, find)
	if after.Partial || len(after.Candidates) != 1 || after.Candidates[0].Batch != v.ID || after.Candidates[0].Ref == first.Candidates[0].Ref {
		t.Fatal("对话没有按重选后的许可重新定位原建议")
	}
	if _, e := a.QueryDictionary(ctx, DictionaryQuestion{Session: id, Intake: dictionaryIntake(t, a, id), Text: "它的出处", Focus: first.Candidates[0].Ref}); e == nil {
		t.Fatal("重选后复活了旧指向")
	}
	if _, e := a.ReviewIME(ctx, reviewCmd(now, 2, "hold", "b")); e != nil {
		t.Fatal(e)
	}
	held := askDictionary(t, a, id, find)
	if held.Partial || len(held.Candidates) != 1 || held.Candidates[0].State != "held" {
		t.Fatal("词表暂缓后对话看不到原决定")
	}
	if _, err := a.ReviewDictionary(ctx, DictionaryReview{Session: id, Review: held.Candidates[0].Review, Choice: "reject", RequestKey: imeDecision(t, a).RequestKey}); err != nil {
		t.Fatal(err)
	}
	final, err := a.ModelCandidates(ctx, q)
	if err != nil || len(final.Items) != 2 || final.Items[1].State != "rejected" || final.Revision != 2 || a.ConfirmDelivery(ctx, final) != nil {
		t.Fatal("对话拒绝后词表未同步", err)
	}
	if jobsPanel(t, a).Usage.All.Total.Known != "150" {
		t.Fatal("重复核算原用量")
	}
	f.replies.check(t, f.wire, 1)
}

func TestIsolatedWordReleaseRequiresEvidence(t *testing.T) {
	for _, state := range []string{"moved", "file", "empty", "foreign", "revoke"} {
		t.Run(state, func(t *testing.T) {
			f := trialNoteCase(t, trialObject)
			ctx, a := t.Context(), f.a
			j, _ := f.receive(t)
			v := f.pending(t, j)
			base := filepath.Join(f.data, "private", "results")
			if err := os.MkdirAll(base, 0700); err != nil {
				t.Fatal(err)
			}
			name := "word-" + v.ID
			target, parked := filepath.Join(base, name), filepath.Join(f.data, "parked")
			switch state {
			case "moved":
				v = f.authorize(t, v)
				if err := os.Rename(target, parked); err != nil {
					t.Fatal(err)
				}
				c := ModelCancellation{Job: j.ID, CancelCommand: CancelCommand{RequestKey: strings.Repeat("f", 32), ExpectedRevision: j.Revision, All: true}}
				if _, e := a.CancelModel(ctx, c); e != ErrConflict {
					t.Error("正式结果暂时失联后仍能拒存", e)
				}
				if err := os.Rename(parked, target); err != nil {
					t.Fatal(err)
				}
			case "file":
				if err := os.WriteFile(target, []byte("外来文件"), 0600); err != nil {
					t.Fatal(err)
				}
			case "foreign":
				if _, err := a.data.SaveSnapshot("results", name, 0, []byte(`{"unrelated":true}`)); err != nil {
					t.Fatal(err)
				}
			case "empty", "revoke":
				if err := os.Mkdir(target, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := a.runModels(ctx); err != nil {
				t.Fatal(err)
			}
			if state != "moved" {
				r, e := a.readModel(j.ID)
				if e != nil {
					t.Fatal(e)
				}
				out, e := model.Lookup(a.data, j.ID, j.Approval, r.Result)
				if e != nil || out.State != "received" || !out.Staged {
					t.Fatal("误把同名入口当成已保存的本批，丢失原回答", e)
				}
				if state == "revoke" {
					f.change(t, j, "stage")
					if err := a.runModels(ctx); err != nil {
						t.Fatal(err)
					}
					checkCleared(t, f.data)
					if current := jobsPanel(t, a); current.Jobs[0].State != "invalid" || current.Usage.Tasks[0].Reason != "stage" {
						t.Fatal("同名入口阻断失权清理")
					}
				}
				if err := os.Rename(target, parked); err != nil {
					t.Fatal("不明入口被更改", err)
				}
				if state == "file" {
					if raw, e := os.ReadFile(parked); e != nil || string(raw) != "外来文件" {
						t.Fatal("同名原件被覆盖")
					}
				}
				if state != "revoke" {
					v = f.authorize(t, f.pending(t, j))
				}
			}
			if state != "revoke" {
				read, e := a.ModelCandidates(ctx, ModelReview{Job: j.ID, Against: f.base})
				if e != nil || !read.Saved || read.Read != v.Read || len(read.Items) != 2 || a.ConfirmDelivery(ctx, read) != nil {
					t.Fatal("恢复后无法按原许可重开正式建议", e)
				}
			}
			f.replies.check(t, f.wire, 1)
		})
	}
}

// 保存决定已经落稳、原结果尚未发布时，另一份同名快照也不能使旧命令取得成功回执。
func TestIsolatedWordStoreDecisionDoesNotProvePublication(t *testing.T) {
	f := trialNoteCase(t, trialObject)
	ctx, a := t.Context(), f.a
	j, _ := f.receive(t)
	v := f.pending(t, j)
	r, err := a.readModel(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	c := IMEResultPermit{Decision: imeDecision(t, a), ID: v.ID, IMEInput: v.IMEInput}
	raw, err := json.Marshal(c.IMEInput)
	if err != nil {
		t.Fatal(err)
	}
	cmd := c.command(policy.Store)
	cmd.WordInput = checksum(raw)
	cmd.Source, cmd.Collection, cmd.Records = "ime-result", c.Mode, []string{r.WordRecord}
	if _, fresh, err := a.policy.Decide(ctx, cmd); err != nil || !fresh {
		t.Fatal("无法落稳保存决定", err)
	}
	if _, err := a.data.SaveSnapshot("results", "word-"+v.ID, 0, []byte(`{"unrelated":true}`)); err != nil {
		t.Fatal(err)
	}
	if err := a.runModels(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SaveIMEResult(ctx, c); err == nil {
		t.Error("错误将同名快照交付为原决定的成功回执")
	}
	if _, err := a.AllowIMEResult(ctx, IMEResultPermit{Decision: imeDecision(t, a), ID: v.ID, IMEInput: v.IMEInput}); err == nil {
		t.Error("为无关快照颁发了读权")
	}
	out, e := model.Lookup(a.data, j.ID, j.Approval, r.Result)
	if e != nil || !out.Staged {
		t.Fatal("原回答提前被清理", e)
	}
	f.change(t, j, "stage")
	if err := a.runModels(ctx); err != nil {
		t.Fatal(err)
	}
	checkCleared(t, f.data)
	f.replies.check(t, f.wire, 1)
}
