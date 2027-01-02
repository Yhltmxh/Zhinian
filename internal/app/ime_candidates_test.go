package app

import (
	"errors"
	"github.com/Yhltmxh/Zhinian/internal/distill"
	"github.com/Yhltmxh/Zhinian/internal/ime"
	"os"
	"slices"
	"strings"
	"testing"
)

func localChoice(q IMEMaterials, against IMERef) IMECandidateQuery {
	q.Fields = slices.Clone(q.Fields[:1])
	return IMECandidateQuery{IMEInput: IMEInput{Selection: q, Mode: "local", Pick: &distill.WordPick{Kind: "word", Start: 1, End: 4}}, Against: against}
}

func sampleChoice(q IMEMaterials, against IMERef) IMECandidateQuery {
	return IMECandidateQuery{IMEInput: IMEInput{Selection: q, Mode: "sample"}, Against: against}
}

func TestIMECandidates(t *testing.T) {
	f := noteFixture(t)
	q := f.choose(t)
	a, ctx := f.a, t.Context()
	local := localChoice(q, f.base)
	v, err := a.IMECandidates(ctx, local)
	if err != nil || len(v.Items) != 1 || v.Items[0].Text != "重庆银行" || v.Items[0].Code != "" || v.Items[0].Original != "" || v.Items[0].Source != "重庆银行接口联调" || v.Mode != "local" || !v.Compared || a.ConfirmDelivery(ctx, v) != nil {
		t.Fatal("标题挑选或缺码展示失败", err)
	}
	tampered := v
	tampered.IMEInput = v.IMEInput.clone()
	tampered.Selection.Fields[0] = q.Fields[1]
	if a.ConfirmDelivery(ctx, tampered) == nil {
		t.Fatal("交付允许替换同批字段号")
	}
	ensureOmitted(t, v, "内部样本", "PostgreSQL", "正文", "合成编号", "知年评估", "别名")
	local.Codes = []string{"chong qing yin hang"}
	current, err := a.IMECandidates(ctx, local)
	if err != nil || current.ID != v.ID || current.Items[0].Code != local.Codes[0] || current.Items[0].Original != "" || current.Items[0].Polyphonic != "重、行" {
		t.Fatal("手工补码改写原建议或未提示核音", err)
	}
	local.Codes[0] = "非法"
	if a.ConfirmDelivery(ctx, current) != nil {
		t.Fatal("调用方改变已冻结的校验输入")
	}
	if bad, err := a.IMECandidates(ctx, local); err == nil || len(bad.Items) != 0 {
		t.Fatal("非法编码未整批拒绝")
	}
	sample := sampleChoice(q, f.base)
	if bad, err := a.IMECandidates(ctx, sample); !errors.Is(err, ErrDenied) || len(bad.Items) != 0 {
		t.Fatal("正常实例提供模拟回答")
	}
	a.imeDemo = true
	both, err := a.IMECandidates(ctx, sample)
	if err != nil || len(both.Items) != 2 || both.Items[0].Original != "chong qing yin hang" || both.Items[1].Source != "PostgreSQL" || both.Items[1].Code != "znpg" || both.Mode != "sample" || a.ConfirmDelivery(ctx, both) != nil {
		t.Fatal("没有完整标注模拟候选或原文", err)
	}
	ensureOmitted(t, both, "内部样本", "正文", "合成编号", "别名")
	if !slices.Equal(both.Items[1].Relations, []IMERelation{{Reason: "shortcut", Line: 1, Text: "知年评估", Code: "znpg"}}) {
		t.Fatal("未按本地读权核实重码")
	}
	sample.Codes = []string{"zhong qing yin hang", "zncs"}
	corrected, err := a.IMECandidates(ctx, sample)
	if err != nil || corrected.ID != both.ID || corrected.Items[0].Original != both.Items[0].Code || corrected.Items[0].Code != sample.Codes[0] || len(corrected.Items[1].Relations) != 0 {
		t.Fatal("不能主动纠正合法拼写或重算冲突", err)
	}
	sample.Codes[1] = "a!"
	if bad, err := a.IMECandidates(ctx, sample); err == nil || len(bad.Items) != 0 {
		t.Fatal("合法候选掩盖其他项的非法短码")
	}
	sample.Codes = nil
	for i := range 6 {
		bad := sample
		switch i {
		case 0:
			bad.Mode = "request"
		case 1:
			bad.Pick = local.Pick
		case 2:
			bad.Selection.Fields = bad.Selection.Fields[:1]
		case 3:
			bad.Against.Read = q.Read
		case 4:
			bad.Codes = []string{"znpg"}
		case 5:
			bad.Against.Version++
		}
		if next, err := a.IMECandidates(ctx, bad); err == nil || len(next.Items) != 0 {
			t.Error("允许伪造来源、拼接选择或借用阅读决定", i)
		}
	}
	revokeIME(t, a, f.base.Read)
	if a.ConfirmDelivery(ctx, both) == nil {
		t.Fatal("授权修订改变后仍交付原冲突")
	}
	sample.Against.Read = ""
	unchecked, err := a.IMECandidates(ctx, sample)
	if err != nil || unchecked.Compared || len(unchecked.Items) != 2 || len(unchecked.Items[1].Relations) != 0 {
		t.Fatal("无读权时应提示无法核对", err)
	}
	ensureOmitted(t, unchecked, "知年评估", "内部样本", "正文")
	if err = os.WriteFile(f.file, []byte(dictionaryNote+"仅改正文"), 0600); err != nil || a.ConfirmDelivery(ctx, unchecked) == nil {
		t.Fatal("交付前未复查原件")
	}
	if h, err := a.ListIME(ctx); err != nil || h.Revision != 1 {
		t.Fatal("待审列表产生新版本")
	}
	ids, err := a.data.SnapshotIDs("results")
	if err != nil || len(ids) > 0 {
		t.Fatal("未批准保存便落盘")
	}
	expectEmptyIME(t, f.target)
}

func TestIMECandidateValidation(t *testing.T) {
	inputs := []distill.WordInput{{Field: "title", Text: "攻略", Evidence: strings.Repeat("a", 64)}, {Field: "tag", Text: "项目", Evidence: strings.Repeat("b", 64)}}
	first := `{"ref":"s1","kind":"word","text":"攻略","code":"gong lve"}`
	second := `{"ref":"s2","kind":"phrase","text":"项目","code":"xm"}`
	one := func(text string) []byte { return []byte("[" + text + "]") }
	if b, err := checkedWords(inputs, nil, one("")); err != nil || len(b.Items) != 0 {
		t.Fatal("空回答应明确表示没有建议")
	}
	for _, code := range []string{"gong lve", "gong lue", "gong lu:e", "gong", "g0ng lve"} {
		hand := ime.Preview(1, []ime.Row{{ID: strings.Repeat("1", 32), Kind: "word", Text: "攻略", Code: code, Selected: true}})
		b, err := checkedWords(inputs, nil, one(strings.Replace(first, "gong lve", code, 1)))
		if (err == nil) != (code == "gong lve") || (err == nil) != (len(hand.Errors) == 0) || (len(b.Items) == 1) != (err == nil) {
			t.Error("手填和建议没有共用拼写规则")
		}
	}
	for _, bad := range []string{strings.Replace(second, "xm", "x!", 1), strings.Replace(second, "xm", "", 1) + "x", strings.Replace(second, "s2", "s1", 1), strings.Replace(second, "项目", "项目/路径", 1), strings.Replace(second, "phrase", "word", 1), strings.Replace(second, "}", ",\"save\":true}", 1)} {
		if b, err := checkedWords(inputs, nil, one(first+","+bad)); err == nil || len(b.Items) != 0 || b.Key != "" {
			t.Error("非法回答进入审阅")
		}
	}
}

func TestIMESimulationIsExplicit(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	q := f.choose(t)
	if v, err := a.PreviewIMENote(ctx, q); err != nil || v.Simulation {
		t.Fatal("普通实例出现模拟建议")
	}
	a.imeDemo = true
	v, err := a.PreviewIMENote(ctx, q)
	if err != nil || !v.Simulation || a.ConfirmDelivery(ctx, v) != nil {
		t.Fatal("没有提供合成试用入口", err)
	}
	v.Simulation = false
	if a.ConfirmDelivery(ctx, v) == nil {
		t.Fatal("模拟标识被篡改后交付")
	}
	q.Fields = q.Fields[:1]
	if v, err := a.PreviewIMENote(ctx, q); err != nil || v.Simulation {
		t.Fatal("选择缩小后仍提供原回答")
	}
}
