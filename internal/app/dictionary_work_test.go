package app

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/ime"
)

func editDecision(t *testing.T, a *App) Decision {
	t.Helper()
	d := imeDecision(t, a)
	var raw [16]byte
	rand.Read(raw[:])
	d.RequestKey = hex.EncodeToString(raw[:])
	return d
}

func startEdit(t *testing.T, a *App, q DictionaryView, ref string) EditRef {
	t.Helper()
	ctx := t.Context()
	cmd := EditCommand{Decision: editDecision(t, a), EditRef: EditRef{Session: q.Session}, Check: q.Check, Target: ref, Change: q.Change}
	r, e := a.ChangeDictionary(ctx, cmd)
	if e != nil || r.Session != q.Session || r.Revision != 1 || r.ID == "" {
		t.Fatal("不能签收本机待办", e)
	}
	if again, e := a.ChangeDictionary(ctx, cmd); again != r || e != nil {
		t.Fatal("重复签收产生新待办", e)
	}
	cmd.Change.Code += "a"
	if _, e = a.ChangeDictionary(ctx, cmd); !errors.Is(e, ErrConflict) {
		t.Fatal("同键改参应拒绝", e)
	}
	return r
}

func editView(t *testing.T, a *App, ref EditRef) DictionaryEdit {
	t.Helper()
	v, e := a.OpenDictionaryEdit(t.Context(), ref)
	if e != nil || v.EditRef != ref || a.ConfirmDelivery(t.Context(), v) != nil {
		t.Fatal("无法复核待办", e)
	}
	return v
}
func editSave(t *testing.T, a *App, v DictionaryEdit) IMESave {
	t.Helper()
	ctx := t.Context()
	permit, e := a.PrepareDictionaryEdit(ctx, EditPrepare{Decision: editDecision(t, a), EditRef: v.EditRef, Check: v.Check})
	if e != nil || permit.Grant == "" || permit.Check != v.Check {
		t.Fatal("未按差异签发本批预览", e)
	}
	return IMESave{Decision: editDecision(t, a), Grant: permit.Grant, Edit: v.EditRef, Check: permit.Check, Keep: v.Keep}
}

func TestDictionaryWorkContinuesHeldIntoTwoVersions(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	id := dictionaryChat(t, a)
	_, rows := chosenTrial(t, f, "sample")
	commitRows(t, a, acceptRows(t, a, f.base, rows))
	second := allowVersion(t, a, 2)
	first := askDictionary(t, a, id, "有没有 PostgreSQL？上次为什么没采用？")
	candidate := first.Candidates[0]
	const sentence = "把它改成 pgsql，加进词典。"
	cmd := followDictionary(t, a, id, candidate.Ref, sentence)
	if _, e := a.ChangeDictionary(ctx, EditCommand{Decision: editDecision(t, a), EditRef: EditRef{Session: id}, Change: cmd.Change, Check: cmd.Check, Target: candidate.Ref}); e == nil {
		t.Fatal("不得自动恢复暂缓项")
	}
	r, e := a.ReviewDictionary(ctx, DictionaryReview{Session: id, Review: candidate.Review, Choice: "resume", RequestKey: editDecision(t, a).RequestKey})
	if e != nil {
		t.Fatal(e)
	}
	proposal := followDictionary(t, a, id, r.Ref, sentence)
	work := startEdit(t, a, proposal, r.Ref)
	v := editView(t, a, work)
	if v.State != "pending" || v.Base != 2 || v.Before != nil || v.After == nil || v.After.Code != "pgsql" || v.Trace == nil || v.Trace.Code != "znpg" || v.Trace.ID != candidate.Batch || v.Blocked || v.Changes == nil || len(v.Changes.Added) != 1 || len(v.Changes.Unchanged) != 2 {
		t.Fatal("待办未展示正确的差异与来源")
	}
	save := editSave(t, a, v)
	if h, e := a.ListIME(ctx); e != nil || h.Revision != 2 {
		t.Fatal("未确认已写词典")
	}
	for _, bad := range []IMESave{
		{Decision: save.Decision, Grant: save.Grant},
		{Decision: save.Decision, Grant: save.Grant, Edit: work, Check: "错"},
	} {
		if _, e := a.SaveIME(ctx, bad); e == nil {
			t.Fatal("普通保存或过期差异绕过确认")
		}
	}
	third := commitRows(t, a, save)
	if third.Version != 3 {
		t.Fatal("未保存第三版")
	}
	state := editView(t, a, work)
	if state.State != "saved" || state.Receipt == nil || *state.Receipt != third || state.After != nil {
		t.Fatal("只允许查保存回执")
	}
	ensureOmitted(t, state, "PostgreSQL", "pgsql", "重庆银行")
	if unread := askDictionary(t, a, id, "现在呢？"); unread.Status != "unreadable" {
		t.Fatal("未另准读取新版")
	}
	thirdRef := allowVersion(t, a, 3)
	summary, e := a.QueryDictionary(ctx, DictionaryQuestion{Intake: dictionaryIntake(t, a, id), Session: id, Text: "现在呢？", After: work.ID})
	if e != nil || summary.Counts == nil || summary.Counts.Phrases != 2 || summary.Counts.Adopted != 2 || len(summary.Entries) != 1 || summary.Entries[0].Code != "pgsql" {
		t.Fatal("未按回执指向刚保存的行", e)
	}
	row := summary.Entries[0]
	four := followDictionary(t, a, id, row.Ref, "把刚才的短码改成 pgdb。")
	next := startEdit(t, a, four, row.Ref)
	changed := editView(t, a, next)
	if changed.Before == nil || changed.Before.Code != "pgsql" || changed.After.Code != "pgdb" || changed.Before.ID != changed.After.ID || changed.Trace.ID != candidate.Batch || len(changed.Changes.Changed) != 1 || len(changed.Changes.Unchanged) != 2 {
		t.Fatal("改码未保留原行与出处")
	}
	if commitRows(t, a, editSave(t, a, changed)).Version != 4 {
		t.Fatal("没有第四版")
	}
	fourth := allowVersion(t, a, 4)
	for _, from := range []IMERef{second, thirdRef} {
		d, e := a.CompareIME(ctx, IMECompare{From: from, To: fourth, Revision: 4})
		if e != nil || len(d.Changes.Unchanged) != 2 || len(d.Changes.Added)+len(d.Changes.Changed) != 1 || len(d.Changes.Removed) != 0 || from == thirdRef && len(d.Changes.Changed) != 1 || from == second && len(d.Changes.Added) != 1 {
			t.Fatal("两页版本差异不符", e)
		}
	}
	expectEmptyIME(t, f.target)
	if j, e := a.ListChatJobs(ctx); e != nil || j.Overall.Count != 0 || len(j.Jobs) > 0 {
		t.Fatal("调用了模型", e)
	}
	got := exportDictionaryTrial(t, a, fourth, f.target)
	if got != handDictionaryTrial(t) || !strings.HasSuffix(got[0], "...\n重庆银行\tchong qing yin hang\t100\n") || !strings.HasSuffix(got[1], "\n知年评估\tznpg\t1\nPostgreSQL\tpgdb\t1\n") {
		t.Fatal("第 4 版两份成品必须与相同行序的手填词表逐字节相同")
	}
	if raw, e := os.ReadFile(f.file); e != nil || string(raw) != dictionaryNote {
		t.Fatal("合成笔记被改动")
	}
	t.Logf("第 4 版个人词 %d 字节、快捷短语 %d 字节，与独立手填样本一致", len(got[0]), len(got[1]))
}

// 另起全新的资料根，手填相同的四版。原件、行号和待办不同不应影响成品。
func handDictionaryTrial(t *testing.T) [2]string {
	t.Helper()
	a, _, target := exportFixture(t)
	rows := []ime.Row{{ID: strings.Repeat("8", 32), Kind: "phrase", Text: "知年评估", Code: "znpg", Selected: true}}
	var ref IMERef
	for version := uint64(1); version <= 4; version++ {
		switch version {
		case 2:
			rows = append(rows, ime.Row{ID: strings.Repeat("6", 32), Kind: "word", Text: "重庆银行", Code: "chong qing yin hang", Selected: true})
		case 3:
			rows = append(rows, ime.Row{ID: strings.Repeat("7", 32), Kind: "phrase", Text: "PostgreSQL", Code: "pgsql", Selected: true})
		case 4:
			rows[2].Code = "pgdb"
		}
		saveRows(t, a, ref, rows)
		ref = allowVersion(t, a, version)
	}
	return exportDictionaryTrial(t, a, ref, target)
}

func exportDictionaryTrial(t *testing.T, a *App, ref IMERef, target string) [2]string {
	t.Helper()
	_, cmd := exportOffer(t, a, exportQuery(t, a, ref, "first", ""))
	expectEmptyIME(t, target)
	dir := filepath.Join(target, finishExport(t, a, cmd).ID)
	if list, e := os.ReadDir(dir); e != nil || len(list) != 2 {
		t.Fatal("独立目录内应只有两份词表")
	}
	var files [2]string
	for i, name := range []string{"zhinian.dict.yaml", "zhinian_phrase.txt"} {
		raw, e := os.ReadFile(filepath.Join(dir, name))
		if e != nil {
			t.Fatal("缺少成品")
		}
		files[i] = string(raw)
	}
	return files
}

func correctEdit(t *testing.T, a *App, ref EditRef, text, code string) EditRef {
	t.Helper()
	next, e := a.ChangeDictionary(t.Context(), EditCommand{Decision: editDecision(t, a), EditRef: ref, Change: chat.Change{Action: "correct", Text: text, Code: code}})
	if e != nil || next.ID != ref.ID || next.Revision != ref.Revision+1 {
		t.Fatal("不能更正未提交的修改", e)
	}
	return next
}

func TestDictionaryEditManualChanges(t *testing.T) {
	a := chatDemo(t, t.TempDir())
	ctx := t.Context()
	id := dictionaryChat(t, a)
	missing := askDictionary(t, a, id, "新增个人词 重庆银行")
	ref := startEdit(t, a, missing, "")
	p := editView(t, a, ref)
	if !p.Blocked || p.Polyphonic == "" || len(p.Errors) == 0 || p.After.Code != "" {
		t.Fatal("缺码和多音字应同时提示")
	}
	if _, e := a.PrepareDictionaryEdit(ctx, EditPrepare{Decision: editDecision(t, a), EditRef: ref, Check: p.Check}); e == nil {
		t.Fatal("允许准备缺码项")
	}
	next := correctEdit(t, a, ref, "重庆银行", "chong qing yin hang")
	if a.ConfirmDelivery(ctx, p) == nil {
		t.Fatal("更正后仍显示旧差异")
	}
	ready := editView(t, a, next)
	if ready.Blocked || ready.Trace != nil || ready.Polyphonic == "" || len(ready.Changes.Added) != 1 {
		t.Fatal("更正后应提示核对读音")
	}
	commitRows(t, a, editSave(t, a, ready))
	initial := allowVersion(t, a, 1)
	row := openVersion(t, a, initial).Rows[0]
	for i, c := range []struct {
		text, word, code string
		selected         bool
	}{
		{"排除 重庆银行", "重庆银行", "chong qing yin hang", false},
		{"把重庆银行的词面改成重阳银行", "重阳银行", "chong qing yin hang", false},
		{"把重阳银行的拼音改为 chong yang yin hang", "重阳银行", "chong yang yin hang", false},
		{"恢复使用重阳银行", "重阳银行", "chong yang yin hang", true},
	} {
		q := askDictionary(t, a, id, c.text)
		if len(q.Entries) != 1 {
			t.Fatal("未定位原词")
		}
		v := editView(t, a, startEdit(t, a, q, q.Entries[0].Ref))
		if v.Before == nil || v.Before.ID != row.ID || v.After.ID != row.ID || v.After.Text != c.word || v.After.Code != c.code || v.After.Selected != c.selected || v.Blocked {
			t.Fatal("修改后没有保留原行或选用状态", i)
		}
		if (i == 1 || i == 2) && len(v.Changes.Added)+len(v.Changes.Changed)+len(v.Changes.Removed) != 0 {
			t.Fatal("排除行不应计入选用差异")
		}
		commitRows(t, a, editSave(t, a, v))
		allowVersion(t, a, uint64(i+2))
	}
	dup := editView(t, a, startEdit(t, a, askDictionary(t, a, id, "新增个人词 重阳银行 拼音 chong yang yin hang"), ""))
	if !dup.Blocked || len(dup.Errors) == 0 || len(dup.Relations) == 0 {
		t.Fatal("重复词条未拦截")
	}
}

func TestDictionaryEditSharedManualConflicts(t *testing.T) {
	f := noteFixture(t)
	a, id := f.a, dictionaryChat(t, f.a)
	r := startEdit(t, a, askDictionary(t, a, id, "新增快捷短语 新评估 短码 znpg"), "")
	v := editView(t, a, r)
	if v.Blocked || !v.Keep || len(v.Relations) == 0 || v.Relations[0].Text != "知年评估" {
		t.Fatal("手填冲突可明确保留")
	}
	cmd := editSave(t, a, v)
	wrong := cmd
	wrong.Keep = false
	if _, err := a.SaveIME(t.Context(), wrong); err == nil {
		t.Fatal("绕过保留重码确认")
	}
	commitRows(t, a, cmd)
}

func TestDictionaryEditCorrectCancelAndCrossPage(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	id := dictionaryChat(t, a)
	other := dictionaryChat(t, a)
	q := askDictionary(t, a, id, "把知年评估的短码改成 pgsql")
	target := q.Entries[0].Ref
	for _, c := range []EditCommand{
		{EditRef: EditRef{Session: id}, Target: "", Check: q.Check, Change: q.Change},
		{EditRef: EditRef{Session: id}, Target: q.Entries[0].ID, Check: q.Check, Change: q.Change},
		{EditRef: EditRef{Session: id}, Target: target, Check: q.Check, Change: chat.Change{Action: "add", Text: "脱离来源", Kind: "phrase", Code: "fake"}},
		{EditRef: EditRef{Session: other}, Target: target, Check: q.Check, Change: q.Change},
	} {
		c.Decision = editDecision(t, a)
		if _, e := a.ChangeDictionary(ctx, c); e == nil {
			t.Fatal("伪造或未明确的目标必须拒绝")
		}
	}
	ref := startEdit(t, a, q, target)
	list, e := a.ListDictionaryEdits(ctx, id)
	if e != nil || len(list.Items) != 1 || list.Items[0].EditRef != ref || a.ConfirmDelivery(ctx, list) != nil {
		t.Fatal("两页看不到同一待办", e)
	}
	if hidden, e := a.ListDictionaryEdits(ctx, other); e != nil || len(hidden.Items) != 0 {
		t.Fatal("串入另一会话")
	}
	v := editView(t, a, ref)
	old := editSave(t, a, v)
	priors := editView(t, a, ref)
	release := EditPrepare{Decision: editDecision(t, a), EditRef: ref, Check: priors.Check}
	if _, e = a.PrepareDictionaryEdit(ctx, release); !errors.Is(e, ErrUploadBusy) {
		t.Fatal("不能无提示抢占", e)
	}
	if _, e = a.PrepareIME(ctx, IMEPrepare{Decision: editDecision(t, a), Base: 1, Read: f.base.Read}); !errors.Is(e, ErrUploadBusy) {
		t.Fatal("手填覆盖待办预览", e)
	}
	release.Release = old.Grant
	if _, e = a.PrepareDictionaryEdit(ctx, release); e != nil {
		t.Fatal("明确接手", e)
	}
	wrongRelease := release
	wrongRelease.Release = ""
	if _, e = a.PrepareDictionaryEdit(ctx, wrongRelease); e == nil {
		t.Fatal("重交不能更换放弃的预览号")
	}
	if _, e = a.SaveIME(ctx, old); e == nil {
		t.Fatal("另一页接手后不能再提交旧预览")
	}
	ready := make(chan struct{})
	results := make(chan EditRef, 2)
	var wg sync.WaitGroup
	for _, code := range []string{"one", "two"} {
		c := EditCommand{Decision: editDecision(t, a), EditRef: ref, Change: chat.Change{Action: "correct", Text: "知年评估", Code: code}}
		wg.Go(func() {
			<-ready
			if r, err := a.ChangeDictionary(ctx, c); err == nil {
				results <- r
			} else if !errors.Is(err, ErrConflict) {
				t.Error(err)
			}
		})
	}
	close(ready)
	wg.Wait()
	close(results)
	if len(results) != 1 {
		t.Fatal("两页同时修改必须只有一个签收")
	}
	r := <-results
	if _, e = a.OpenDictionaryEdit(ctx, ref); e == nil {
		t.Fatal("旧待办修订不再可用")
	}
	pending := editView(t, a, r)
	cmd := editSave(t, a, pending)
	cancel := EditCommand{Decision: editDecision(t, a), EditRef: r, Change: chat.Change{Action: "cancel"}}
	done, e := a.ChangeDictionary(ctx, cancel)
	if e != nil || editView(t, a, done).State != "cancelled" {
		t.Fatal("未取消待办", e)
	}
	if _, e = a.SaveIME(ctx, cmd); e == nil {
		t.Fatal("已取消后不许保存")
	}
	if again, e := a.ChangeDictionary(ctx, cancel); e != nil || again != done {
		t.Fatal("取消丢回执", e)
	}
}

func TestDictionaryEditLostSaveAcrossRestart(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data, target := t.TempDir(), t.TempDir()
	a := openExportApp(t, data, target)
	ctx := t.Context()
	id := dictionaryChat(t, a)
	r := startEdit(t, a, askDictionary(t, a, id, "添加快捷短语 合成 短码 hc"), "")
	v := editView(t, a, r)
	lost := editSave(t, a, v)
	a.Stop()
	closeApp(t, a)
	a = openExportApp(t, data, target)
	a.imeDemo = true
	if _, err := a.SaveIME(ctx, lost); err == nil {
		t.Fatal("过期预览不可复用")
	}
	p := editView(t, a, r)
	if p.Check != v.Check || p.State != "pending" {
		t.Fatal("重启没有恢复原差异")
	}
	save := editSave(t, a, p)
	if _, err := a.SaveIME(ctx, save); err != nil {
		t.Fatal("提交后模拟丢回执", err)
	}
	a.Stop()
	closeApp(t, a)
	a = reopenIME(t, data, target)
	a.imeDemo = true
	receipt := editView(t, a, r)
	if receipt.Receipt == nil || receipt.Receipt.Version != 1 {
		t.Fatal("没有从版本清单恢复回执")
	}
	if again, e := a.SaveIME(ctx, save); e != nil || again != *receipt.Receipt {
		t.Fatal("重交未按同一命令核账", e)
	}
	save.Edit.Revision++
	if _, e := a.SaveIME(ctx, save); e == nil {
		t.Fatal("同键换修订")
	}
	if list, e := a.ListIME(ctx); e != nil || list.Revision != 1 {
		t.Fatal("丢回执后多写版本")
	}
	expectEmptyIME(t, target)
}

func TestDictionaryEditRestrictedOriginAtCommit(t *testing.T) {
	for _, kind := range []string{"external", "field", "review", "session", "base", "copy"} {
		t.Run(kind, func(t *testing.T) {
			f := noteFixture(t)
			a, ctx := f.a, t.Context()
			id := dictionaryChat(t, a)
			sample, rows := chosenTrial(t, f, "sample")
			var v DictionaryEdit
			revision := uint64(1)
			if kind == "copy" {
				commitRows(t, a, acceptRows(t, a, f.base, rows))
				allowVersion(t, a, 2)
				revision = 2
				got := askDictionary(t, a, id, "复制 重庆银行")
				copy := startEdit(t, a, got, got.Entries[0].Ref)
				if !editView(t, a, copy).Blocked {
					t.Fatal("相同副本必须先纠正")
				}
				v = editView(t, a, correctEdit(t, a, copy, "重庆银联", "chong qing yin lian"))
				if v.Trace == nil || v.Before.ID == v.After.ID {
					t.Fatal("新行丢失来源")
				}
			} else {
				q := askDictionary(t, a, id, "继续审阅 重庆银行")
				v = editView(t, a, startEdit(t, a, q, q.Candidates[0].Ref))
			}
			cmd := editSave(t, a, v)
			switch kind {
			case "field", "copy":
				revokeIME(t, a, sample.Selection.Fields[1].Grant)
			case "external":
				if err := os.WriteFile(f.file, []byte(dictionaryNote+"更改"), 0600); err != nil {
					t.Fatal(err)
				}
			case "session":
				s, _ := a.policy.Status()
				revokeIME(t, a, a.chatSession(s, id).Read)
			case "base":
				revokeIME(t, a, f.base.Read)
			case "review":
				q := askDictionary(t, a, id, "查看待审")
				if _, err := a.ReviewDictionary(ctx, DictionaryReview{Session: id, Review: q.Candidates[0].Review, Choice: "hold", RequestKey: editDecision(t, a).RequestKey}); err != nil {
					t.Fatal(err)
				}
			}
			if a.ConfirmDelivery(ctx, v) == nil {
				t.Fatal("交付了失效的原件或决定")
			}
			if _, err := a.SaveIME(ctx, cmd); err == nil {
				t.Fatal("旧确认提交成功")
			}
			if h, e := a.ListIME(ctx); e != nil || h.Revision != revision {
				t.Fatal("失效后推进了版本")
			}
			if state, e := a.OpenDictionaryEdit(ctx, v.EditRef); e == nil {
				ensureOmitted(t, state, "重庆", "知年评估", "PostgreSQL")
			}
			expectEmptyIME(t, f.target)
		})
	}
}

func TestDictionaryEditApprovalCoversReference(t *testing.T) {
	a := chatDemo(t, t.TempDir())
	id := dictionaryChat(t, a)
	r := startEdit(t, a, askDictionary(t, a, id, "新增个人词 知年 拼音 zhi nian"), "")
	s := editSave(t, a, editView(t, a, r))
	e := imeEntry{Command: s, Record: s.Check}
	before := e.approval(1)
	e.Command.Edit.Revision++
	if before.IMEOrigins == e.approval(1).IMEOrigins {
		t.Fatal("清单尚未补标记时决定也须绑定待办修订")
	}
	e.Command = s
	e.Command.Check = id
	if before.IMEOrigins == e.approval(1).IMEOrigins {
		t.Fatal("清单尚未补标记时决定也须绑定原差异")
	}
}

func TestDictionaryEditShowsExistingConflict(t *testing.T) {
	a := chatDemo(t, t.TempDir())
	id := dictionaryChat(t, a)
	rows := syntheticRows()
	rows[3].Code = rows[1].Code
	commitRows(t, a, acceptRows(t, a, IMERef{}, handRows(rows)))
	allowVersion(t, a, 1)
	q := askDictionary(t, a, id, "把知年的词面改为知春")
	v := editView(t, a, startEdit(t, a, q, q.Entries[0].Ref))
	if !v.Keep || len(v.Conflicts) != 1 || v.Conflicts[0].Reason != "shortcut" || v.Conflicts[0].Left.Text != rows[3].Text || v.Conflicts[0].Right.Text != rows[1].Text {
		t.Fatal("要求确认保留的冲突均须显示双方")
	}
}

func TestDictionaryEditReceiptChecksReadAndStore(t *testing.T) {
	a := chatDemo(t, t.TempDir())
	ctx := t.Context()
	id := dictionaryChat(t, a)
	q := askDictionary(t, a, id, "新增个人词 知年 拼音 zhi nian")
	c := EditCommand{Decision: editDecision(t, a), EditRef: EditRef{Session: id}, Check: q.Check, Change: q.Change}
	r, e := a.ChangeDictionary(ctx, c)
	if e != nil {
		t.Fatal(e)
	}
	cmd := editSave(t, a, editView(t, a, r))
	commitRows(t, a, cmd)
	s, _ := a.policy.Status()
	session := a.chatSession(s, id)
	revokeIME(t, a, session.Store)
	if again, err := a.ChangeDictionary(ctx, c); err != nil || again != r {
		t.Error("仅查回执无需继续写入许可", err)
	}
	revokeIME(t, a, session.Read)
	if _, err := a.SaveIME(ctx, cmd); err == nil {
		t.Error("会话撤权后仍可用旧命令查回执")
	}
}

func TestDictionaryEditLongPhrase(t *testing.T) {
	a := chatDemo(t, t.TempDir())
	id := dictionaryChat(t, a)
	text := strings.Repeat("🌸", 256)
	first := askDictionary(t, a, id, "新增快捷短语 "+text+" 短码 hh")
	work := startEdit(t, a, first, "")
	commitRows(t, a, editSave(t, a, editView(t, a, work)))
	allowVersion(t, a, 1)
	for _, phrase := range []string{"查找 " + text, "排除 " + text} {
		v := askDictionary(t, a, id, phrase)
		if len(v.Entries) != 1 || v.Entries[0].Text != text {
			t.Fatal("快捷短语限制须按码点与手填一致")
		}
	}
}

func TestDictionaryEditDecisionsHaveSeparateKeys(t *testing.T) {
	a := chatDemo(t, t.TempDir())
	ctx := t.Context()
	id := dictionaryChat(t, a)
	q := askDictionary(t, a, id, "新增个人词 知年 拼音 zhi nian")
	c := EditCommand{Decision: editDecision(t, a), EditRef: EditRef{Session: id}, Check: q.Check, Change: q.Change}
	r, e := a.ChangeDictionary(ctx, c)
	if e != nil {
		t.Fatal(e)
	}
	v := editView(t, a, r)
	if _, e := a.PrepareDictionaryEdit(ctx, EditPrepare{EditRef: r, Decision: c.Decision, Check: v.Check}); e == nil {
		t.Fatal("接手不能用签收键")
	}
	p := EditPrepare{Decision: editDecision(t, a), EditRef: r, Check: v.Check}
	permit, e := a.PrepareDictionaryEdit(ctx, p)
	if e != nil {
		t.Fatal(e)
	}
	change := EditCommand{Decision: editDecision(t, a), EditRef: r, Change: chat.Change{Action: "cancel"}}
	change.RequestKey = p.RequestKey
	if _, e = a.ChangeDictionary(ctx, change); e == nil {
		t.Fatal("取消不能用预览键")
	}
	save := IMESave{Decision: editDecision(t, a), Edit: r, Grant: permit.Grant, Check: v.Check}
	save.RequestKey = c.RequestKey
	if _, e := a.SaveIME(ctx, save); e == nil {
		t.Fatal("保存不能用签收键")
	}
}

func TestDictionaryEditIntentRequiresExplicitFocus(t *testing.T) {
	a := chatDemo(t, t.TempDir())
	ctx := t.Context()
	id := setupChat(t, a)
	saveRows(t, a, IMERef{}, syntheticRows())
	allowVersion(t, a, 1)
	text := "刚那条的简码我想换一个，就用 pgdb 吧"
	q := ChatQuery{Session: id, Intake: chatIntake(t, a, id), Input: chat.Input{Question: text}, Step: "dictionary.intent"}
	preview, err := a.PreviewChat(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	job, err := a.SubmitChat(ctx, ChatSubmission{ChatQuery: q, Decision: editDecision(t, a), Scope: preview.Scope, Ticket: preview.Ticket, Dispatch: true})
	if err != nil || a.runChats(ctx) != nil {
		t.Fatal("离线意图未完成", err)
	}
	hint := func(ref string) DictionaryView {
		got, e := a.QueryDictionary(ctx, DictionaryQuestion{Session: id, Intake: dictionaryIntake(t, a, id), Hint: job.ID, Focus: ref})
		if e != nil || a.ConfirmDelivery(ctx, got) != nil {
			t.Fatal("意图未核实", e)
		}
		return got
	}
	if got := hint(""); got.Status != "clarify" || got.Change.Action != "" {
		t.Fatal("不能直接让模型指定目标")
	}
	found := askDictionary(t, a, id, "查找 zncs")
	focus := found.Entries[0].Ref
	sentence := hint(focus)
	if sentence.Change.Code != "pgdb" || sentence.Entries[0].Code != "zncs" {
		t.Fatal("未区分建议和现状")
	}
	r := startEdit(t, a, sentence, focus)
	if h, e := a.ListIME(ctx); e != nil || h.Revision != 1 {
		t.Fatal("意图建议自动写了词条")
	}
	commitRows(t, a, editSave(t, a, editView(t, a, r)))
	allowVersion(t, a, 2)
	if got := askDictionary(t, a, id, "查找 pgdb"); len(got.Entries) != 1 {
		t.Fatal("确认后未查到新短码")
	}
	jobs, err := a.ListChatJobs(ctx)
	if err != nil || len(jobs.Jobs) != 1 || jobs.Overall.Count != 1 {
		t.Fatal("本机更新额外调用了模型", err)
	}
}

func TestDictionaryEditParallelReceiptAndStaleBase(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	session := dictionaryChat(t, a)
	obsolete := startEdit(t, a, askDictionary(t, a, session, "新增快捷短语 旧待办 短码 jdb"), "")
	old := editView(t, a, obsolete)
	next := startEdit(t, a, askDictionary(t, a, session, "新增快捷短语 合成演示 短码 hcys"), "")
	save := editSave(t, a, editView(t, a, next))
	var wg sync.WaitGroup
	var receipts [2]IMESaved
	ready := make(chan struct{})
	for i := range receipts {
		wg.Go(func() {
			<-ready
			var err error
			receipts[i], err = a.SaveIME(ctx, save)
			if err != nil {
				t.Error(err)
			}
		})
	}
	close(ready)
	wg.Wait()
	if receipts[0] != receipts[1] || receipts[0].Version != 2 {
		t.Fatal("同一命令必须查回同一回执")
	}
	if current := editView(t, a, obsolete); current.State != "stale" || current.After != nil || current.Check != "" {
		t.Fatal("其他操作另存新版后，不能继续显示旧差异")
	}
	if _, e := a.PrepareDictionaryEdit(ctx, EditPrepare{Decision: editDecision(t, a), EditRef: obsolete, Check: old.Check}); e == nil {
		t.Fatal("旧修订被接受")
	}
	cancel := EditCommand{Decision: editDecision(t, a), EditRef: obsolete, Change: chat.Change{Action: "cancel"}}
	r, e := a.ChangeDictionary(ctx, cancel)
	if e != nil || editView(t, a, r).State != "cancelled" {
		t.Fatal("不能清理失效的待办", e)
	}
	if h, e := a.ListIME(ctx); e != nil || h.Revision != 2 {
		t.Fatal("并发操作写入多版", e)
	}
	v := openVersion(t, a, allowVersion(t, a, 2))
	if len(v.Rows) != 2 || v.Rows[1].Code != "hcys" {
		t.Fatal("保存夹带了其他待办")
	}
	expectEmptyIME(t, f.target)
}
