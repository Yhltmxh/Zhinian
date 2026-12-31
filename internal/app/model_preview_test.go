package app

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func setupModelPreview(t *testing.T) (noteCase, IMEMaterials, ModelPreview) {
	t.Helper()
	f := noteFixture(t)
	q := f.choose(t)
	if _, err := f.a.SetModelSettings(t.Context(), modelChange()); err != nil {
		t.Fatal(err)
	}
	v, err := f.a.PreviewModel(t.Context(), q)
	if err != nil || f.a.ConfirmDelivery(t.Context(), v) != nil {
		t.Fatal("无法预览本批", err)
	}
	return f, q, v
}

func TestModelPreviewIsLocal(t *testing.T) {
	f := noteFixture(t)
	ctx, a := t.Context(), f.a
	q := f.choose(t)
	if v, err := a.PreviewModel(ctx, q); !errors.Is(err, ErrInvalid) || len(v.Fields) != 0 {
		t.Fatal("未配置也交付原文", err)
	}
	before, _ := a.policy.Head()
	c := modelChange()
	if _, err := a.SetModelSettings(ctx, c); err != nil {
		t.Fatal(err)
	}
	v, err := a.PreviewModel(ctx, q)
	want := []policy.Fragment{{Ref: "s1", Field: "title", Text: "重庆银行接口联调"}, {Ref: "s2", Field: "tag", Text: "PostgreSQL"}}
	if err != nil || v.Head != before || !v.Simulation || !digestID.MatchString(v.Scope) || !slices.Equal(v.Fields, want) || v.Recipient.Profile != c.Profiles.Global || v.Recipient.Override || v.Template.Step != "dictionary.suggest" || a.ConfirmDelivery(ctx, v) != nil {
		t.Fatal("未按全局设置展示两项", err)
	}
	ensureOmitted(t, v, "内部样本", "正文", "别名", "合成编号", "其他标记", "znpg", q.Note, q.Read, q.Fields[0].Grant, q.Fields[1].ID, "ZHINIAN-OFFLINE-", "price", "budget")
	c.RequestKey, c.ExpectedRevision = secondKey, 1
	alt := c.Profiles.Global
	alt.Name, alt.Account, alt.OutputTokens = "special", "test-b", 256
	c.Profiles.Dictionary = &alt
	if _, err := a.SetModelSettings(ctx, c); err != nil {
		t.Fatal(err)
	}
	if a.ConfirmDelivery(ctx, v) == nil {
		t.Fatal("配置已变仍交付旧预览")
	}
	next, err := a.PreviewModel(ctx, q)
	if err != nil || !next.Recipient.Override || next.Recipient.Profile != alt || next.Scope == v.Scope || a.ConfirmDelivery(ctx, next) != nil {
		t.Fatal("未采用词典专用选项", err)
	}
	one, err := a.PreviewModel(ctx, IMEMaterials{IMENote: q.IMENote, Fields: q.Fields[1:]})
	if err != nil || one.Scope == next.Scope || len(one.Fields) != 1 || one.Fields[0].Ref != "s1" || one.Fields[0].Text != "PostgreSQL" {
		t.Fatal("换字段仍用相同范围或编号未重排")
	}
	ensureOmitted(t, one, "重庆银行", "内部样本")
	q.Fields[0] = q.Fields[1]
	if a.ConfirmDelivery(ctx, next) != nil {
		t.Fatal("调用者修改了后台冻结的选择")
	}
	for _, bad := range [][]IMEFieldRef{nil, q.Fields, {{ID: q.Fields[0].ID, Grant: q.Read}}, {{ID: strings.Repeat("e", 64), Grant: q.Fields[0].Grant}}} {
		got, err := a.PreviewModel(ctx, IMEMaterials{IMENote: q.IMENote, Fields: bad})
		if err == nil || len(got.Fields) != 0 {
			t.Fatal("错误引用仍可预览")
		}
	}
	after, err := a.policy.Head()
	if err != nil || before != after {
		t.Fatal("预览改变许可")
	}
	checkModelEffects(t, f)
}

func checkModelEffects(t *testing.T, f noteCase) {
	t.Helper()
	for _, area := range []string{"attempts", "usage", "results", "ime-reviews"} {
		ids, err := f.a.data.SnapshotIDs(area)
		if err != nil || len(ids) > 0 {
			t.Fatal("产生尝试、Token 用量或候选", area, err)
		}
	}
	if job, err := f.a.Jobs(); err != nil || len(job.Jobs) > 0 {
		t.Fatal("产生了任务", err)
	}
	if raw, err := os.ReadFile(f.file); err != nil || string(raw) != dictionaryNote || openVersion(t, f.a, f.base).Revision != 1 {
		t.Fatal("改变了原件或词典")
	}
	expectEmptyIME(t, f.target)
}

func TestModelPreviewRecheck(t *testing.T) {
	f, q, v := setupModelPreview(t)
	a, ctx := f.a, t.Context()
	for _, edit := range []func(*ModelPreview){
		func(n *ModelPreview) { n.Simulation = false }, func(n *ModelPreview) { n.Template.Instruction += "另外附带正文" },
		func(n *ModelPreview) { n.Fields[0].Text = "伪造原文"; n.Scope = strings.Repeat("1", 64) },
		func(n *ModelPreview) { n.Recipient.Profile.OutputTokens++ }, func(n *ModelPreview) { n.Head.Revision++ },
	} {
		n := v
		n.Fields = slices.Clone(v.Fields)
		edit(&n)
		if a.ConfirmDelivery(ctx, n) == nil {
			t.Fatal("预览被篡改后交付")
		}
	}
	if _, err := a.Revoke(ctx, RevokeCommand{Decision: imeDecision(t, a), Grant: q.Fields[1].Grant}); err != nil {
		t.Fatal(err)
	}
	if a.ConfirmDelivery(ctx, v) == nil {
		t.Fatal("撤销后交付旧原文")
	}
	if got, err := a.PreviewModel(ctx, q); err == nil || len(got.Fields) != 0 {
		t.Fatal("撤销后重新取得了原文")
	}
}

func TestModelPreviewExternalEdit(t *testing.T) {
	f, q, v := setupModelPreview(t)
	if err := os.WriteFile(f.file, []byte(dictionaryNote+"其他变化"), 0600); err != nil {
		t.Fatal(err)
	}
	if f.a.ConfirmDelivery(t.Context(), v) == nil {
		t.Fatal("整版变化仍交付")
	}
	if got, err := f.a.PreviewModel(t.Context(), q); err == nil || len(got.Fields) != 0 {
		t.Fatal("对变化后的原件沿用旧选择")
	}
}

func TestModelPreviewCannotReplaceBinding(t *testing.T) {
	f, q, old := setupModelPreview(t)
	ctx, a := t.Context(), f.a
	fields, err := a.IMENoteFields(ctx, f.note)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.AllowIMEField(ctx, IMEFieldPermit{Decision: imeDecision(t, a), IMENote: f.note, Field: fields.Fields[2].ID}); err != nil {
		t.Fatal(err)
	}
	next, err := a.PreviewModel(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	old.Head = next.Head
	if a.ConfirmDelivery(ctx, old) == nil {
		t.Error("以新修订冒充原预览")
	}
	c := modelChange()
	c.RequestKey, c.ExpectedRevision = secondKey, 1
	c.Profiles.Global.OutputTokens++
	if _, err := a.SetModelSettings(ctx, c); err != nil {
		t.Fatal(err)
	}
	latest, err := a.PreviewModel(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	next.Recipient, next.Scope = latest.Recipient, latest.Scope
	if a.ConfirmDelivery(ctx, next) == nil {
		t.Error("更改选项和范围后冒充原预览")
	}
}
