package chat

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Change 仅表示用户明示的拟改项，未核对对象前不能签收，更不能代替另存授权。
type Change struct {
	// Action 为新增、改词面、改编码、排除、恢复、复制或继续审阅。已签收后可另发 correct 或 cancel。
	Action string `json:"action"`
	// Kind 在新增或指定编码类型时用于区分个人词和快捷短语。
	Kind string `json:"kind,omitzero"`
	// Text 保持本次要求中的词面。
	Text string `json:"text,omitzero"`
	// Code 只保留明示的新编码。是否合法由整表预览判断。
	Code string `json:"code,omitzero"`
}

var (
	// 与 target 支持的本机指代一致。只接受句尾独立的入词典说明，不截去其他要求。
	editSubject   = regexp.MustCompile(subjectStart + `(?:(?:` + recentObject + `|上面那条|这条建议)(?:短语|词条)?\s*的?)?` + subjectEnd)
	addToBook     = regexp.MustCompile(`[，,]\s*(?:加进|加入)词典$`)
	codeRequest   = regexp.MustCompile(`^短码.*` + codeAssignment)
	addChange     = regexp.MustCompile(`^(?:新增|添加|加入)\s*(个人词|快捷短语)\s*([^，,。！？?!；;\r\n]+?)(?:\s*[，,]?\s*(拼音|短码|简码)\s*[:：]?\s*([A-Za-z0-9 ]+))?$`)
	replaceChange = regexp.MustCompile(`^把\s*([^，,。！？?!；;\r\n]+?)\s*的\s*(词面|名称|拼音|短码|简码)\s*(?:改成|改为|换成|换为|设为)\s*([^，,。！？?!；;\r\n]+?)(?:[，,]\s*(?:加进|加入)词典)?$`)
	shortChange   = regexp.MustCompile(`^把\s*(它|这条|刚才那条)\s*(?:改成|改为|换成)\s*([a-z0-9]+)(?:[，,]\s*(?:加进|加入)词典)?$`)
	chooseChange  = regexp.MustCompile(`^(排除|恢复使用|恢复|重新选用|继续审阅|继续处理|复制)\s*([^，,。！？?!；;\r\n]+)$`)
)

func unquote(value string) string {
	v := strings.TrimSpace(value)
	for _, pair := range [][2]string{{"「", "」"}, {"“", "”"}, {"\"", "\""}} {
		if len(v) >= len(pair[0])+len(pair[1]) && strings.HasPrefix(v, pair[0]) && strings.HasSuffix(v, pair[1]) {
			return v[len(pair[0]) : len(v)-len(pair[1])]
		}
	}
	return v
}

// 只将明确的指代交由本机会话定位。普通词面和编码仍需搜索全部匹配，不能默认第一条。
func target(term string, c Change) Operation {
	switch strings.TrimSpace(term) {
	case "它", "这条", "上面那条", "刚才", "刚才那条", "刚那条", "这一条", "这条建议":
		return Operation{Action: "focus", Change: c}
	}
	name := unquote(term)
	if name == "" || utf8.RuneCountInString(name) > 256 {
		return Operation{Action: "clarify"}
	}
	return Operation{Action: "find", Term: name, Change: c}
}

func editRequest(q string) (Operation, bool) {
	if m := addChange.FindStringSubmatch(q); m != nil {
		k := "word"
		if m[1] == "快捷短语" {
			k = "phrase"
		}
		text := unquote(m[2])
		if text == "" || m[3] != "" && (m[3] == "拼音") != (k == "word") {
			return Operation{Action: "clarify"}, true
		}
		return Operation{Action: "add", Change: Change{Action: "add", Kind: k, Text: text, Code: strings.TrimSpace(m[4])}}, true
	}
	if m := shortChange.FindStringSubmatch(q); m != nil {
		return target(m[1], Change{Action: "code", Kind: "phrase", Code: m[2]}), true
	}
	if codeLabel.MatchString(q) {
		if code := assignedCode(addToBook.ReplaceAllString(q, ""), editSubject); code != "" {
			return Operation{Action: "focus", Change: Change{Action: "code", Kind: "phrase", Code: code}}, true
		}
		// “短码”也能引出查找条件。含赋值动词但不够明确时不能把整段当成查询词。
		if codeRequest.MatchString(q) {
			return Operation{Action: "clarify"}, true
		}
	}
	if m := replaceChange.FindStringSubmatch(q); m != nil {
		value := unquote(m[3])
		if m[2] == "词面" || m[2] == "名称" {
			return target(m[1], Change{Action: "text", Text: value}), true
		}
		kind := "phrase"
		if m[2] == "拼音" {
			kind = "word"
		} else if !lowerCode.MatchString(value) {
			// 点名词条与“加进词典”的旧句式也不能把两个备选或追加命令当成一个短码。
			return Operation{Action: "clarify"}, true
		}
		return target(m[1], Change{Action: "code", Kind: kind, Code: value}), true
	}
	if m := chooseChange.FindStringSubmatch(q); m != nil {
		action := map[string]string{"排除": "exclude", "恢复": "restore", "恢复使用": "restore", "重新选用": "restore", "继续审阅": "adopt", "继续处理": "adopt", "复制": "copy"}[m[1]]
		return target(m[2], Change{Action: action}), true
	}
	return Operation{}, false
}
