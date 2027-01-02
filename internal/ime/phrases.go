package ime

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var shortcut = regexp.MustCompile(`^[a-z]{2,16}$`)

const tableHeader = "# Rime table\n# coding: utf-8\n#@/db_name\tzhinian_phrase.txt\n#@/db_type\ttabledb\n"

func checkPhrase(row Row) (string, string) {
	s := row.Text
	if s == "" || !utf8.ValidString(s) || utf8.RuneCountInString(s) > 256 || strings.TrimSpace(s) != s || strings.HasPrefix(s, "#") {
		return "text", "phrase"
	}
	// 短语表按行、Tab 分列，# 开头能改变元数据。禁止分隔符和可伪装行首的方向控制，
	// 保留表情序列里的连接符。链接、标签与模板只作原文写入数据列。
	for _, ch := range s {
		if unicode.IsControl(ch) || ch == '\ufeff' || ch == '\u2028' || ch == '\u2029' || unicode.Is(unicode.Bidi_Control, ch) {
			return "text", "phrase"
		}
	}
	if !shortcut.MatchString(row.Code) {
		return "code", "shortcut"
	}
	return "", ""
}
