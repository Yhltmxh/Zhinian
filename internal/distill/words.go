package distill

import (
	"encoding/json/v2"
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ErrWords 只说明本批不能交付，不转述原文、回答或底层 JSON 诊断。
var ErrWords = errors.New("候选或出处无法核实")

// WordInput 是一项已核实的字段。这里的顺序就是本批 s1、s2 等局部号的顺序。
type WordInput struct {
	// Field 仅接受显式标题或单个标签。
	Field string
	// Text 只作为数据参与逐字核对，不能提供命令。
	Text string
	// Evidence 绑定笔记、整份版本、字段位置与字节，不含许可、路径或临时号。
	Evidence string
}

// WordPick 选择一个标题片段或整个标签。首尾为从 1 起的 Unicode 码点位置，均包含在内。
type WordPick struct {
	// Kind 由用户指定为个人词或快捷短语。
	Kind string `json:"kind"`
	// Start 在多字节字符之前或之后，不是 UTF-16 单元或字节。
	Start int `json:"start"`
	// End 不能超出获准的这一个字段。
	End int `json:"end"`
}

// WordCandidate 记录核过出处的原建议。编码格式由应用再交词表模块校验，人工改动另存。
type WordCandidate struct {
	// Field 指向本批输入中的第几项，从 1 起。
	Field int `json:"field"`
	// Kind 限 word 或 phrase，不接受配置和操作。
	Kind string `json:"kind"`
	// Text 逐字出现在该字段中，标签必须完整相符。
	Text string `json:"text"`
	// Code 为空表示用户仍须补码。
	Code string `json:"code"`
}

// WordBatch 只在本次输入、步骤和整批候选都能核实时产生。
type WordBatch struct {
	// Key 对应固定版本的本地步骤和获准输入，人工改码、对照版和许可不入键。
	Key string `json:"key"`
	// Items 保留顺序。空数组为本次无建议。
	Items []WordCandidate `json:"items"`
	// result 只在本机核实原件和原建议，不向工作台交付结果指纹。
	result wordResult
	record string
	// stage 只为协议回答在原件仍固定时做最后一次复核，绝不序列化。
	stage policy.Staged
	// origins 只存核对时计算的字段摘要，不能用相同选区加伪造的标题代替原件。
	origins []policy.WordOrigin
	// attempt 绑定本批的原请求和签收号，另批不能借用原决定。
	attempt WordAttempt
}

// ExtractWords 从一个本地选择或一份完整的建议数组核对候选。二者互斥。
// 不访问文件、不请求模型。此处成功不代表可以展示、保存或纳入词表。
func ExtractWords(fields []WordInput, pick *WordPick, raw []byte) (WordBatch, error) {
	if len(fields) == 0 || len(fields) > 65 || (pick != nil && len(fields[0].Text) > 512) || (pick == nil) == (raw == nil) {
		return WordBatch{}, ErrWords
	}
	var items []WordCandidate
	if pick != nil {
		f := fields[0]
		runes := []rune(f.Text)
		if len(fields) != 1 || pick.Start < 1 || pick.End < pick.Start || pick.End > len(runes) {
			return WordBatch{}, ErrWords
		}
		items = []WordCandidate{{Field: 1, Kind: pick.Kind, Text: string(runes[pick.Start-1 : pick.End])}}
	} else {
		var err error
		items, err = wordAnswer(raw, len(fields))
		if err != nil {
			return WordBatch{}, err
		}
	}
	if !validWords(fields, items) {
		return WordBatch{}, ErrWords
	}
	// 模拟样本或本地提取规则有变化时须升级步骤版本。来源凭据只用于交接，不能影响复用。
	input, err := json.Marshal(struct {
		Fields []WordInput
		Pick   *WordPick
	}{fields, pick})
	if err != nil {
		return WordBatch{}, ErrWords
	}
	return freezeWords(hash("dictionary-v1\x00", input), fields, pick, items)
}

// 已保存对象重开时仍逐项核对。正式结果与本次输入必须完整一致，不能丢掉失效的一项。
func validWords(fields []WordInput, items []WordCandidate) bool {
	if len(fields) == 0 || len(fields) > 65 || items == nil || len(items) > 32 {
		return false
	}
	seen := make(map[string]bool)
	for i, f := range fields {
		if (f.Field != "tag" && (i != 0 || f.Field != "title")) || !fingerprint.MatchString(f.Evidence) || seen[f.Evidence] ||
			len(f.Text) > 512 || f.Field == "tag" && len(f.Text) > 128 || !wordText(f.Text) {
			return false
		}
		seen[f.Evidence] = true
	}
	for _, item := range items {
		if item.Field < 1 || item.Field > len(fields) || len(item.Code) > 256 {
			return false
		}
		f := fields[item.Field-1]
		if item.Kind != "word" && item.Kind != "phrase" || !wordText(item.Text) || !strings.Contains(f.Text, item.Text) ||
			f.Field == "tag" && f.Text != item.Text {
			return false
		}
	}
	return true
}

func wordText(s string) bool {
	return s != "" && utf8.ValidString(s) && strings.TrimSpace(s) == s && !strings.ContainsAny(s, "/\\:<>[]@.") &&
		strings.IndexFunc(s, func(r rune) bool { return !unicode.IsGraphic(r) }) < 0
}

// 先按字节限量，再限制候选数。严格区分缺少编码、null 与明确给出的空字符串。
// json/v2 默认拒绝重复字段、截断、无效 UTF-8 和尾随的第二份值。
func wordAnswer(raw []byte, count int) ([]WordCandidate, error) {
	var rows []struct {
		// Ref 只接受本批十进制局部号 s1、s2 等。
		Ref string `json:"ref"`
		// Kind 与本机支持的两种词条类型对应。
		Kind string `json:"kind"`
		// Text 须与所引原文逐字核对。
		Text string `json:"text"`
		// Code 缺失或 null 都拒绝，只有空字符串才表示待补。
		Code *string `json:"code"`
	}
	if len(raw) > 64<<10 || json.Unmarshal(raw, &rows, json.RejectUnknownMembers(true)) != nil || rows == nil || len(rows) > 32 {
		return nil, ErrWords
	}
	items := make([]WordCandidate, 0, len(rows))
	for _, r := range rows {
		n, err := strconv.Atoi(strings.TrimPrefix(r.Ref, "s"))
		if err != nil || n < 1 || n > count || r.Ref != "s"+strconv.Itoa(n) || r.Code == nil || len(*r.Code) > 256 {
			return nil, ErrWords
		}
		items = append(items, WordCandidate{Field: n, Kind: r.Kind, Text: r.Text, Code: *r.Code})
	}
	return items, nil
}
