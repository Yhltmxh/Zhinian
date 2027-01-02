package ime

import (
	"reflect"
	"strings"
	"testing"
)

func phrase(id int, text, code string) Row {
	r := word(id, text, code)
	r.Kind = "phrase"
	return r
}

const testHeader = "# Rime table\n# coding: utf-8\n#@/db_name\tzhinian_phrase.txt\n#@/db_type\ttabledb\n"

func TestPhraseText(t *testing.T) {
	for _, text := range []string{"知年测试短语", "Zhinian Notes", "你好，Codex!", "请回复 {name} #1", "👨‍👩‍👦", "中文·English", "A", strings.Repeat("𠀀", 256), "<img src=\"https://example.invalid/\">", "patch: {menu/page_size: 10}"} {
		for _, code := range []string{"zn", "zncs", strings.Repeat("x", 16)} {
			p := Preview(1, []Row{word(1, "知年", "zhi nian"), phrase(2, text, code)})
			if len(p.Errors) != 0 || p.Table != testHeader+text+"\t"+code+"\t1\n" || p.Phrases != 1 || p.Words != 1 || p.Dictionary != Preview(1, []Row{word(1, "知年", "zhi nian")}).Dictionary {
				t.Fatalf("个人词与快捷短语必须分别输出，短语长度 %d，短码长度 %d", len(text), len(code))
			}
		}
	}
}

func TestPhraseFields(t *testing.T) {
	check := func(r Row, field, reason string) {
		t.Helper()
		r.Selected = false
		p := Preview(1, []Row{phrase(1, "第一句", "dyj"), r})
		if len(p.Errors) != 1 || p.Errors[0] != (Issue{Line: 2, Field: field, Reason: reason}) || p.Table != "" || p.Dictionary != "" || p.Phrases != 0 || p.Words != 0 {
			t.Fatalf("坏短语应整批退回，字段 %s，诊断 %v", field, p.Errors)
		}
	}
	for _, text := range []string{"", " ", "　", " 前", "后 ", "\u00a0前", "后\u3000", strings.Repeat("𠀀", 257), "句\tmn\t8", "行\n另一行", "断\r行", "控\x00制", "控\x7f制", "中\u0085文", "行\u2028末", "行\u2029末", "双向\u202e骗", "# comment", "#@/db_type", "# Rime table", "\ufeff# coding: utf-8", "坏\xfe"} {
		check(phrase(2, text, "dd"), "text", "phrase")
	}
	for _, code := range []string{"", "a", "词", "ab cd", "ab\t", "ab\n", "cd1", "ab_", "zN", "a\xfe", strings.Repeat("z", 17)} {
		check(phrase(2, "快回", code), "code", "shortcut")
	}
}

func TestShortcuts(t *testing.T) {
	rows := []Row{phrase(1, "测试", "zncs"), word(2, "知年", "zhi nian"), phrase(3, "临时排除", "zncs"), phrase(4, "另一句", "zncs"), phrase(5, "第三句", "zncs")}
	rows[2].Selected = false
	p := Preview(9, rows)
	expected := []Notice{{Line: 4, Related: 1, Reason: "shortcut"}, {Line: 5, Related: 1, Reason: "shortcut"}}
	if len(p.Errors) > 0 || p.Phrases != 3 || p.Table != testHeader+"测试\tzncs\t1\n另一句\tzncs\t1\n第三句\tzncs\t1\n" || !reflect.DeepEqual(p.Notices, expected) {
		t.Fatal("同短码未按原行号提示并保留三句", p.Notices)
	}
	rows[0].Selected = false
	rows[3].Code = "other"
	if got := Preview(9, rows); len(got.Errors) > 0 || len(got.Notices) != 0 || got.Phrases != 2 {
		t.Fatal("换码和排除后仍冲突")
	}
}
