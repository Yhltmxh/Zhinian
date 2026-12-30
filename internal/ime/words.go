// Package ime 只从有序条目和版本生成词表，不持有许可、目录或版本状态。
package ime

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxRows 计入已排除的行，不能借选择状态绕开接收上限。
const MaxRows = 1000

var rowID = regexp.MustCompile(`^[0-9a-f]{32}$`)
var pinyin = regexp.MustCompile(`^[a-z]+( [a-z]+)*$`)

// Row 是一条手填记录。排除时仍校验原文和编码。
type Row struct {
	// ID 为 32 位小写十六进制稳定编号，编辑时不随内容变化。
	ID string `json:"id"`
	// Kind 表示词表类型，个人词为 word。
	Kind string `json:"kind"`
	// Text 是输入的原文，不修剪空白。
	Text string `json:"text"`
	// Code 是以半角空格分隔的小写拼音。
	Code string `json:"code"`
	// Selected 只控制是否列入输出。
	Selected bool `json:"selected"`
}

// Issue 只定位输入，不复制原文。
type Issue struct {
	// Line 是本批未筛选的原始行号，从 1 开始。
	Line int `json:"line"`
	// Field 定位到原文、编码或整行。
	Field string `json:"field"`
	// Reason 为稳定的诊断码，由工作台解释。
	Reason string `json:"reason"`
}

// Result 返回全批校验结果。任一行无效时不交付部分词表。
type Result struct {
	// Errors 按原顺序列出需要更正的行。
	Errors []Issue `json:"errors"`
	// Words 为实际输出的个人词数。
	Words int `json:"words"`
	// Dictionary 是含文件头、Tab 和末尾 LF 的完整 UTF-8 文本。
	Dictionary string `json:"dictionary"`
}

// Preview 按传入顺序校验并生成指定正整数版本的个人词表。调用者管理版本和权限。
func Preview(version uint64, rows []Row) Result {
	var result Result
	if len(rows) > MaxRows {
		return Result{Errors: []Issue{{Line: MaxRows + 1, Field: "row", Reason: "limit"}}}
	}
	if version == 0 {
		return Result{Errors: []Issue{{Field: "batch", Reason: "version"}}}
	}
	seen := make(map[string]bool, len(rows))
	for i, row := range rows {
		field, reason := "row", ""
		switch {
		case !rowID.MatchString(row.ID) || seen[row.ID]:
			reason = "identity"
		case row.Kind != "word":
			reason = "kind"
		default:
			field, reason = checkWord(row)
		}
		seen[row.ID] = true
		if reason != "" {
			result.Errors = append(result.Errors, Issue{Line: i + 1, Field: field, Reason: reason})
		}
	}
	if len(result.Errors) > 0 {
		return result
	}
	var dictionary strings.Builder
	fmt.Fprintf(&dictionary, "# Rime dictionary\n# encoding: utf-8\n---\nname: zhinian\nversion: \"%d\"\nsort: by_weight\nuse_preset_vocabulary: false\n...\n", version)
	for _, row := range rows {
		if row.Selected {
			fmt.Fprintf(&dictionary, "%s\t%s\t100\n", row.Text, row.Code)
			result.Words++
		}
	}
	result.Dictionary = dictionary.String()
	return result
}

func checkWord(row Row) (string, string) {
	n := utf8.RuneCountInString(row.Text)
	if n == 0 || n > 32 {
		return "text", "han"
	}
	for _, ch := range row.Text {
		// Han 脚本还包括部首等符号，不能把它们当作词中字。〇也可作为汉字。
		if ch != '〇' && (!unicode.Is(unicode.Han, ch) || !unicode.Is(unicode.Lo, ch)) {
			return "text", "han"
		}
	}
	if !pinyin.MatchString(row.Code) {
		return "code", "pinyin"
	}
	if strings.Count(row.Code, " ")+1 != n {
		return "code", "syllables"
	}
	return "", ""
}
