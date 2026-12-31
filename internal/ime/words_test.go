package ime

import (
	"fmt"
	"strings"
	"testing"
)

func word(id int, text, code string) Row {
	return Row{ID: fmt.Sprintf("%032x", id), Kind: "word", Text: text, Code: code, Selected: true}
}

func TestPersonalWords(t *testing.T) {
	rows := []Row{word(1, "知年", "zhi nian"), word(2, "知年青湖", "zhi nian qing hu")}
	rows[1].Selected = false
	got := Preview(1, rows)
	if len(got.Errors) > 0 || got.Words != 1 || !strings.HasSuffix(got.Dictionary, "...\n知年\tzhi nian\t100\n") || !strings.Contains(got.Dictionary, "version: \"1\"\n") {
		t.Fatal("未按行选择生成预览")
	}
	rows[1].Selected = true
	rows[1].Text, rows[1].Code = "攻略", "gong lve"
	if p := Preview(2, rows); len(p.Errors) != 0 || p.Words != 2 || !strings.HasSuffix(p.Dictionary, "知年\tzhi nian\t100\n攻略\tgong lve\t100\n") || strings.Contains(got.Dictionary, "攻略") {
		t.Fatal("重选、改字或行序异常")
	}
}

func TestWordFields(t *testing.T) {
	for _, tc := range []struct{ text, code, field, reason string }{
		{"知年", "", "code", "pinyin"},
		{"知年", "zhi", "code", "syllables"},
		{"知年", "zhi  nian", "code", "pinyin"},
		{"年", "nian2", "code", "pinyin"},
		{"知", "ZhI", "code", "pinyin"},
		{"知", " zhī", "code", "pinyin"},
		{"A", "a", "text", "han"},
		{"知\t年", "zhi nian", "text", "han"},
		{"知\n年", "zhi nian", "text", "han"},
		{"知\xff", "zhi", "text", "han"},
		{"知", "zhi\xff", "code", "pinyin"},
		{"", "zhi", "text", "han"},
		{strings.Repeat("知", 33), strings.TrimSpace(strings.Repeat("zhi ", 33)), "text", "han"},
	} {
		rows := []Row{word(1, "知年", "zhi nian"), word(2, tc.text, tc.code)}
		rows[1].Selected = false
		p := Preview(1, rows)
		if len(p.Errors) == 0 || p.Errors[0].Line != 2 || p.Errors[0].Field != tc.field || p.Errors[0].Reason != tc.reason || p.Dictionary != "" || p.Words != 0 {
			t.Errorf("未拒绝排除行中的 %s %s，或泄出部分表", tc.field, tc.reason)
		}
	}
	limit := word(1, strings.Repeat("知", 32), strings.TrimSpace(strings.Repeat("zhi ", 32)))
	if len(Preview(1, []Row{limit}).Errors) != 0 {
		t.Fatal("未放行 32 字")
	}
}

func TestBatchBoundary(t *testing.T) {
	rows := make([]Row, 1001)
	for i := range rows {
		rows[i] = word(i+1, "知", "zhi")
		rows[i].Selected = i == 0
	}
	if p := Preview(1, rows[:1000]); len(p.Errors) != 0 || p.Words != 1 {
		t.Fatal("临界批次失败")
	}
	if p := Preview(1, rows); len(p.Errors) != 1 || p.Errors[0].Line != 1001 || p.Dictionary != "" {
		t.Fatal("排除项未计入上限")
	}
	for _, f := range []func(*Row){func(r *Row) { r.ID = "" }, func(r *Row) { r.ID = rows[0].ID }, func(r *Row) { r.Kind = "custom" }} {
		bad := rows[1]
		f(&bad)
		if p := Preview(1, []Row{rows[0], bad}); len(p.Errors) == 0 || p.Errors[0].Line != 2 || p.Dictionary != "" {
			t.Fatal("接受未知类型或不可靠行号")
		}
	}
}
