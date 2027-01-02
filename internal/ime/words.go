// Package ime 核对候选和整表，比较版本并生成两表字节，不持有许可、目录或版本状态。
package ime

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxRows 计入已排除的行，不能借选择状态绕开接收上限。
const MaxRows = 1000

var rowID = regexp.MustCompile(`^[0-9a-f]{32}$`)
var pinyin = regexp.MustCompile(`^[a-z]+( [a-z]+)*$`)

// Row 是一条词表记录。排除时仍校验原文和编码。
type Row struct {
	// ID 为 32 位小写十六进制稳定编号，编辑时不随内容变化。
	ID string `json:"id"`
	// Kind 表示词表类型，个人词为 word，快捷短语为 phrase。
	Kind string `json:"kind"`
	// Text 是输入的原文，不修剪空白。
	Text string `json:"text"`
	// Code 是以半角空格分隔的小写拼音或连续的短码。
	Code string `json:"code"`
	// Selected 只控制是否列入输出。
	Selected bool `json:"selected"`
}

// Issue 只定位输入，不复制原文。
type Issue struct {
	// Line 是本批未筛选的原始行号，从 1 开始。
	Line int `json:"line"`
	// Related 仅在重复选择时指向首个选中行。
	Related int `json:"related,omitzero"`
	// Field 定位到原文、编码或整行。
	Field string `json:"field"`
	// Reason 为稳定的诊断码，由工作台解释。
	Reason string `json:"reason"`
}

// Notice 说明两条选用行之间需要核对的关系，不携带正文。
type Notice struct {
	// Line 按未筛选的整个草稿编号。候选审阅时按保存版和候选的组合顺序编号。
	Line int `json:"line"`
	// Related 指向关联行。草稿预览只连同组首行或跨表项，逐项审阅列出所有关联。
	Related int `json:"related"`
	// Reason 由工作台映射为核对或换码提示。
	Reason string `json:"reason"`
}

// Result 返回全批校验结果。任一行无效时不交付部分词表。
type Result struct {
	// Errors 按原顺序列出需要更正的行。
	Errors []Issue `json:"errors"`
	// Notices 不影响临时预览，保留冲突需在后续操作中明确决定。
	Notices []Notice `json:"notices"`
	// Phrases 为实际输出的短语数。
	Phrases int `json:"phrases"`
	// Table 是独立的短语表，编码不插入空格。
	Table string `json:"table"`
	// Words 为实际输出的个人词数。
	Words int `json:"words"`
	// Dictionary 是含文件头、Tab 和末尾 LF 的完整 UTF-8 文本。
	Dictionary string `json:"dictionary"`
}

// Preview 按传入顺序校验并生成指定正整数版本的两表。调用者管理版本和权限。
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
		if !rowID.MatchString(row.ID) || seen[row.ID] {
			reason = "identity"
		} else {
			field, reason = checkValue(row)
		}
		seen[row.ID] = true
		if reason != "" {
			result.Errors = append(result.Errors, Issue{Line: i + 1, Field: field, Reason: reason})
		}
	}
	if len(result.Errors) == 0 {
		result.Errors = duplicates(rows)
	}
	if len(result.Errors) > 0 {
		return result
	}
	var dictionary, table strings.Builder
	table.WriteString(tableHeader)
	result.Notices = analyze(rows)
	fmt.Fprintf(&dictionary, "# Rime dictionary\n# encoding: utf-8\n---\nname: zhinian\nversion: \"%d\"\nsort: by_weight\nuse_preset_vocabulary: false\n...\n", version)
	for _, row := range rows {
		if !row.Selected {
			continue
		}
		if row.Kind == "word" {
			fmt.Fprintf(&dictionary, "%s\t%s\t100\n", row.Text, row.Code)
			result.Words++
			continue
		}
		fmt.Fprintf(&table, "%s\t%s\t1\n", row.Text, row.Code)
		result.Phrases++
	}
	result.Table = table.String()
	result.Dictionary = dictionary.String()
	return result
}

// 手填和待审建议共用这个顺序，始终先核原文再检查编码。
func checkValue(row Row) (string, string) {
	switch row.Kind {
	case "word":
		return checkWord(row)
	case "phrase":
		return checkPhrase(row)
	default:
		return "row", "kind"
	}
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
	for syllable := range strings.SplitSeq(row.Code, " ") {
		if _, ok := slices.BinarySearch(syllables, syllable); !ok {
			return "code", "spelling"
		}
	}
	return "", ""
}
