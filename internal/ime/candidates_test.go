package ime

import (
	"slices"
	"testing"
)

func TestReviewSpelling(t *testing.T) {
	for _, r := range []Row{
		word(1, "攻略", "gong lve"), word(1, "攻略", "gong lue"), word(1, "银行", "yin"), word(1, "Hello", "he"),
		{Kind: "phrase", Text: "PostgreSQL", Code: "znpg", ID: word(1, "", "").ID, Selected: true},
		{Kind: "phrase", Text: "PostgreSQL", Code: "_99", ID: word(1, "", "").ID, Selected: true},
	} {
		hand := Preview(1, []Row{r})
		got, ok := Review(nil, []Row{r})
		if ok != (len(hand.Errors) == 0) || ok != (len(got) == 1) {
			t.Error("候选与手填校验不一致")
		}
	}
	for _, invalid := range []Row{word(1, "A", ""), {Kind: "phrase", Text: "#头", Code: ""}, {Kind: "word", Text: ""}, {Kind: "other"}} {
		if v, ok := Review(nil, []Row{word(1, "正确", "zheng que"), invalid}); ok || len(v) != 0 {
			t.Fatal("缺码绕过原文校验或部分交付")
		}
	}
	if v, ok := Review(nil, nil); !ok || len(v) != 0 {
		t.Fatal("空回答被拒")
	}
}

func TestReviewConflicts(t *testing.T) {
	before := []Row{{Kind: "phrase", Text: "知年评估", Code: "znpg", Selected: true}, word(2, "银行", "yin hang"), {Kind: "phrase", Text: "排除", Code: "free"}}
	proposed := []Row{{Kind: "word", Text: "重庆银行", Code: "chong qing yin hang"}, {Kind: "phrase", Text: "PostgreSQL", Code: "znpg"},
		{Kind: "word", Text: "银行", Code: "yin xing"}, {Kind: "phrase", Text: "别的", Code: "free"},
		{Kind: "word", Text: "银航", Code: "yin hang"}, {Kind: "phrase", Text: "相同按键", Code: "yinhang"}, {Kind: "word", Text: "未补"}, {Kind: "phrase", Text: "未补"},
		{Kind: "phrase", Text: "PostgreSQL", Code: "znpg"}}
	got, ok := Review(before, proposed)
	if !ok || len(got) != len(proposed) || got[0].Polyphonic != "重、行" || len(got[3].Relations) != 0 || !got[6].Missing || !got[7].Missing {
		t.Fatal("缺码、多音字或排除项核对错误")
	}
	for _, tc := range []struct {
		index, other int
		reason       string
	}{{1, 1, "shortcut"}, {2, 2, "reading"}, {4, 2, "homophone"}, {5, 2, "cross"}, {1, 12, "duplicate"}, {8, 5, "duplicate"}} {
		if !slices.Contains(got[tc.index].Relations, Notice{Line: tc.index + len(before) + 1, Related: tc.other, Reason: tc.reason}) {
			t.Errorf("没有定位%s的两端", tc.reason)
		}
	}
	if proposed[0].Selected || !before[0].Selected {
		t.Fatal("检查改变选择状态")
	}
}

func TestReviewAllConflicts(t *testing.T) {
	existing := []Row{
		{Kind: "phrase", Text: "PostgreSQL", Code: "znpg", Selected: true},
		{Kind: "phrase", Text: "知年评估", Code: "znpg", Selected: true},
		{Kind: "phrase", Text: "另一项", Code: "znpg", Selected: true},
		{Kind: "phrase", Text: "已排除", Code: "znpg"},
	}
	got, ok := Review(existing, []Row{existing[0]})
	if !ok || len(got) != 1 || !slices.Equal(got[0].Relations, []Notice{{Line: 5, Related: 1, Reason: "duplicate"}, {Line: 5, Related: 2, Reason: "shortcut"}, {Line: 5, Related: 3, Reason: "shortcut"}}) {
		t.Fatal("完全重复掩盖其他已保留的同码条目")
	}
}
