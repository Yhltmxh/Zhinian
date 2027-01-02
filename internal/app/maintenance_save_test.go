package app

import (
	"errors"
	"testing"
)

func maintain(t *testing.T, a *App, id, text, focus string, prev ...string) DictionaryView {
	t.Helper()
	ctx := t.Context()
	q := DictionaryQuestion{Session: id, Mode: "maintenance", Text: text, Focus: focus, Intake: dictionaryIntake(t, a, id)}
	if len(prev) > 0 {
		q.Previous = prev[0]
	}
	v, err := a.QueryDictionary(ctx, q)
	if err != nil || a.ConfirmDelivery(ctx, v) != nil {
		t.Fatal("未核对维护操作", err)
	}
	return v
}

func confirmCard(t *testing.T, a *App, v DictionaryView, choice string) MaintenanceDecision {
	t.Helper()
	if v.Proposal == nil {
		t.Fatal("缺少临时变更", v.Status, v.Action)
	}
	return MaintenanceDecision{Session: v.Session, Intake: v.Intake, Check: v.Proposal.Check, Choice: choice, Keep: v.Proposal.Keep && choice == "save", Decision: editDecision(t, a)}
}

func TestDictionaryMaintenanceFlow(t *testing.T) {
	ctx := t.Context()
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	id := maintenanceSession(t, a)
	v := maintain(t, a, id, "新增快捷短语 收到，稍后回复。 短码 sdhf", "")
	c := confirmCard(t, a, v, "save")
	if work, e := a.ListDictionaryEdits(ctx, id); e != nil || len(work.Items) != 0 || work.Preview != "" {
		t.Fatal("只预览就占用待办或整表")
	}
	if read, e := a.ReadDictionary(ctx, id, v.Check); e != nil || read.Proposal == nil || a.ConfirmDelivery(ctx, read) != nil {
		t.Fatal("临时变更复核失败", e)
	}
	r, e := a.FinishMaintenance(ctx, c)
	if e != nil || r.Receipt == nil || r.Receipt.Version != 1 {
		t.Fatal("未一次确认保存首版", e)
	}
	if again, e := a.FinishMaintenance(ctx, c); e != nil || again.Receipt == nil || *again.Receipt != *r.Receipt {
		t.Fatal("未查回原回执", e)
	}
	if unread := maintain(t, a, id, "查短码 sdhf", ""); unread.Status != "unreadable" {
		t.Fatal("保存附带了阅读许可")
	}
	allowVersion(t, a, 1)
	v = maintain(t, a, id, "“收到，稍后回复。”的短码是什么？", "")
	if len(v.Entries) != 1 || v.Entries[0].Code != "sdhf" {
		t.Fatal("未找到短语")
	}
	focus := v.Entries[0].Ref
	original := maintain(t, a, id, "把它的短码改成 sh", focus)
	old := confirmCard(t, a, original, "save")
	if _, e := a.QueryDictionary(ctx, DictionaryQuestion{Session: id, Mode: "maintenance", Intake: dictionaryIntake(t, a, id), Text: "短码 hx", Previous: original.Intake}); e == nil {
		t.Fatal("不能在继续改码时省略原目标")
	}
	renamed := maintain(t, a, id, "短码 hx", focus, original.Intake)
	if renamed.Proposal == nil || renamed.Proposal.After.Code != "hx" || renamed.Proposal.ID != original.Proposal.ID {
		t.Fatal("补充短码时应更正当前预览，不能误发起新查询")
	}
	changed := maintain(t, a, id, "还是用 hf 吧", focus, renamed.Intake)
	current := confirmCard(t, a, changed, "save")
	if _, e = a.FinishMaintenance(ctx, old); e == nil {
		t.Fatal("接受过时确认")
	}
	if _, e = a.FinishMaintenance(ctx, current); e != nil {
		t.Fatal("未保存更正", e)
	}
	ref := allowVersion(t, a, 2)
	opened, e := a.OpenIME(ctx, ref)
	if e != nil || len(opened.Rows) != 1 || opened.Rows[0].Code != "hf" {
		t.Fatal("重写错误", e)
	}
	v = maintain(t, a, id, "排除 收到代号", "")
	if v.Proposal != nil {
		t.Fatal("无目标仍生成预览")
	}
	v = maintain(t, a, id, "查短码 hf", "")
	exclude := maintain(t, a, id, "排除它", v.Entries[0].Ref)
	cancel := confirmCard(t, a, exclude, "cancel")
	if _, e = a.FinishMaintenance(ctx, cancel); e != nil {
		t.Fatal(e)
	}
	if _, e = a.FinishMaintenance(ctx, confirmCard(t, a, exclude, "save")); e == nil {
		t.Fatal("取消仍能保存")
	}
	if work, e := a.ListDictionaryEdits(ctx, id); e != nil || len(work.Items) != 2 {
		t.Fatal("改口或取消产生了多余待办")
	}
}

func TestDictionaryMaintenanceChecks(t *testing.T) {
	ctx := t.Context()
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	id := maintenanceSession(t, a)
	saveRows(t, a, IMERef{}, syntheticRows())
	ref := allowVersion(t, a, 1)
	v := maintain(t, a, id, "把 zncs 的短码改成 znhx", "")
	partial := v
	partial.Partial, partial.Proposal = true, nil
	a.mu.Lock()
	checked, err := a.offerMaintenance(ctx, partial, "")
	a.mu.Unlock()
	if err != nil || checked.Proposal != nil {
		t.Fatal("仅见一条不等于目标唯一", err)
	}
	v = maintain(t, a, id, "把 zncs 的短码改成 znhx", "")
	cmd := confirmCard(t, a, v, "save")
	if !cmd.Keep {
		t.Fatal("重码未提示")
	}
	cmd.Keep = false
	if _, err := a.FinishMaintenance(ctx, cmd); err == nil {
		t.Fatal("擅自保留冲突")
	}
	previewRows(t, a, ref, syntheticRows())
	v = maintain(t, a, id, "把 zncs 的短码改成 hf", "")
	if _, err := a.FinishMaintenance(ctx, confirmCard(t, a, v, "save")); !errors.Is(err, ErrUploadBusy) {
		t.Fatal("替换了别页预览", err)
	}
	if list, e := a.ListDictionaryEdits(ctx, id); e != nil || list.Preview == "" || len(list.Items) != 0 {
		t.Fatal("预览冲突时签收了待办")
	}
	if _, err := a.FinishMaintenance(ctx, confirmCard(t, a, v, "later")); err != nil {
		t.Fatal("未保留待办", err)
	}
	v = maintain(t, a, id, "把 zncs 的短码改成 kj", "")
	cmd = confirmCard(t, a, v, "save")
	revokeIME(t, a, ref.Read)
	if _, err := a.FinishMaintenance(ctx, cmd); err == nil {
		t.Fatal("撤权后仍保存")
	}
}

func TestDictionaryMaintenanceContinueAdd(t *testing.T) {
	ctx := t.Context()
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	id := maintenanceSession(t, a)
	v := maintain(t, a, id, "把知年加进词典", "")
	if v.Proposal == nil || !v.Proposal.Blocked {
		t.Fatal("缺拼音时没有停下补全")
	}
	v = maintain(t, a, id, "拼音 zhi nian", "", v.Intake)
	if v.Proposal == nil || v.Proposal.Blocked || v.Proposal.After.Text != "知年" || v.Proposal.After.Code != "zhi nian" {
		t.Fatal("未接续上次新增")
	}
	if _, e := a.FinishMaintenance(ctx, confirmCard(t, a, v, "cancel")); e != nil {
		t.Fatal(e)
	}
	v = maintain(t, a, id, "新增快捷短语 收到，稍后回复。 短码 sdhf", "")
	old := confirmCard(t, a, v, "save")
	first := v.Proposal.ID
	v = maintain(t, a, id, "还是用 hf 吧", "", v.Intake)
	if v.Proposal == nil || v.Proposal.ID != first || v.Proposal.After.Code != "hf" {
		t.Fatal("新增时不能直接改口")
	}
	if _, e := a.FinishMaintenance(ctx, old); e == nil {
		t.Fatal("改口前的确认被接受")
	}
	if _, e := a.FinishMaintenance(ctx, confirmCard(t, a, v, "save")); e != nil {
		t.Fatal(e)
	}
}

func TestDictionaryCompleteOnlyCurrentMissingCode(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	id := maintenanceSession(t, a)
	for _, tt := range []struct{ text, code string }{
		{"知年", "zhi nian"}, {"goroutine", "gor"},
	} {
		v := maintain(t, a, id, "把"+tt.text+"加到我的词典里", "")
		if v.Proposal == nil || !v.Proposal.Blocked {
			t.Fatal("未输入编码时应停下")
		}
		next := maintain(t, a, id, tt.code, "", v.Intake)
		if next.Proposal == nil || next.Proposal.Blocked || next.Proposal.ID != v.Proposal.ID || next.Proposal.After.Code != tt.code || next.Proposal.After.Text != tt.text {
			t.Error("单独补码没有延续原修改", tt.code)
			continue
		}
		if extra := maintain(t, a, id, tt.code, "", next.Intake); extra.Proposal != nil || extra.Status != "clarify" {
			t.Error("已有编码时仍把普通输入当成补码")
		}
	}
}

func TestDictionaryMaintenanceAmbiguity(t *testing.T) {
	ctx := t.Context()
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	id := maintenanceSession(t, a)
	other := maintenanceSession(t, a)
	rows := syntheticRows()
	rows[3].Code = rows[1].Code
	p := previewRows(t, a, IMERef{}, rows)
	if _, e := a.SaveIME(ctx, IMESave{Decision: imeDecision(t, a), Grant: p.Grant, Keep: true}); e != nil {
		t.Fatal(e)
	}
	allowVersion(t, a, 1)
	request := "把 zncs 的短码改成 sh"
	v := maintain(t, a, id, request, "")
	if v.Proposal != nil || len(v.Entries) != 2 {
		t.Fatal("同码未请用户选定")
	}
	selected, expected := v.Entries[1].Ref, v.Entries[1].ID
	v, e := a.QueryDictionary(ctx, DictionaryQuestion{Session: id, Mode: "maintenance", Selected: selected, Text: request, Intake: dictionaryIntake(t, a, id)})
	if e != nil || v.Proposal == nil || v.Proposal.After.ID != expected || v.Proposal.After.Code != "sh" {
		t.Fatal("未接续选中的第二项", e)
	}
	if cross, err := a.QueryDictionary(ctx, DictionaryQuestion{Session: other, Mode: "maintenance", Focus: selected, Text: "排除它", Intake: dictionaryIntake(t, a, other)}); err == nil || cross.Proposal != nil {
		t.Fatal("跨会话沿用目标")
	}
}
