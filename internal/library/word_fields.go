package library

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

// start、end 是含 BOM 原件里的字节区间。跳过项只提供原因，不把残片当作可选文本。
type wordField struct {
	kind, text, reason string
	start, end         int
}

var propertyName = regexp.MustCompile(`^[\pL\pN_-]+$`)

// 这里不能复用导航标题和标签。导航允许猜标题、合并标签和去掉前缀，词典用途须逐字可追溯。
// 只处理单行标量和简单列表。属性可能跨行、嵌套或重复时，不能确认后续字段的归属。
func wordFields(text string) []wordField {
	unavailable := func(reason string) []wordField {
		return []wordField{{kind: "title", reason: reason}, {kind: "tag", reason: reason}}
	}
	header, _, ok := local.SplitMarkdownHeader(text)
	if !ok {
		return unavailable("complex")
	}
	if header == "" {
		return unavailable("missing")
	}
	title := wordField{kind: "title", reason: "missing"}
	var tags []wordField
	seen := map[string]bool{}
	list, indent := "", -1
	offset := strings.IndexByte(text, '\n') + 1
	for line := range strings.SplitAfterSeq(header, "\n") {
		start := offset
		offset += len(line)
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		// 即使是注释也不接受混合行界，防止下一行其实在别的属性内部。
		if strings.ContainsAny(line, "\r\t\u0085\u2028\u2029") {
			return unavailable("complex")
		}
		raw := strings.Trim(line, " ")
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		depth := len(line) - len(strings.TrimLeft(line, " "))
		if list != "" && strings.HasPrefix(raw, "- ") {
			if indent >= 0 && depth != indent {
				return unavailable("complex")
			}
			indent = depth
			val := strings.Trim(raw[2:], " ")
			// 列表中的嵌套映射会另起一个值，内层引号可以跨行。
			if !closedScalar(val) || !strings.HasPrefix(val, "\"") && !strings.HasPrefix(val, "'") && (strings.Contains(val, ": ") || strings.HasSuffix(val, ":")) {
				return unavailable("complex")
			}
			if list == "tags" {
				tags = append(tags, wordValue("tag", val, start+depth+strings.Index(raw[2:], val)+2))
			}
			continue
		}
		if depth != 0 {
			return unavailable("complex")
		}
		list, indent = "", -1
		name, value, found := strings.Cut(line, ":")
		key := strings.Trim(name, " ")
		if !found || !propertyName.MatchString(key) || seen[key] || value != "" && !strings.HasPrefix(value, " ") {
			return unavailable("complex")
		}
		seen[key] = true
		pos := start + len(name) + 1 + len(value) - len(strings.TrimLeft(value, " "))
		val := strings.Trim(value, " ")
		if val == "" && key != "title" {
			list = key
			continue
		}
		if strings.HasPrefix(val, "[") && !simpleWikiLink(val) {
			items, valid := inlineValues(val, pos)
			if !valid {
				return unavailable("complex")
			}
			if key == "tags" {
				tags = items
			}
			if key == "title" {
				title.reason = "complex"
			}
			continue
		}
		if !closedScalar(val) {
			return unavailable("complex")
		}
		switch key {
		case "title":
			title = wordValue("title", val, pos)
		case "tags":
			tags = append(tags, wordValue("tag", val, pos))
		}
	}
	if len(tags) > 64 {
		tags = []wordField{{kind: "tag", reason: "limit"}}
	}
	if len(tags) == 0 {
		tags = []wordField{{kind: "tag", reason: "missing"}}
	}
	return append([]wordField{title}, tags...)
}

// 只为能确定结束位置的双链保留相邻的独立字段，双链本身不能入选。
func simpleWikiLink(s string) bool {
	return len(s) >= 4 && strings.HasPrefix(s, "[[") && strings.HasSuffix(s, "]]") && !strings.ContainsAny(s[2:len(s)-2], "[]{}#\"'")
}

// 不能把前一项未闭合的引号或集合里的 title 当作新字段。
func closedScalar(s string) bool {
	if s == "" {
		return true
	}
	switch s[0] {
	case '"', '\'':
		return len(s) >= 2 && s[len(s)-1] == s[0] && !strings.Contains(s[1:len(s)-1], s[:1]) && !strings.HasSuffix(s[:len(s)-1], "\\")
	case '[', '{':
		return s == "{}" || simpleWikiLink(s)
	case '&', '!', '?', '-':
		// 锚点、类型和嵌套序列可能另起带引号或集合的跨行值。
		return !strings.ContainsAny(s, "\"'[]{}")
	}
	return true
}

// 只在引号外分隔标签。遇到复杂转义或嵌套时拒绝整段，避免把链接参数误认作下一个标签。
func inlineValues(value string, pos int) ([]wordField, bool) {
	if !strings.HasSuffix(value, "]") {
		return nil, false
	}
	raw := value[1 : len(value)-1]
	if strings.TrimSpace(raw) == "" {
		return nil, true
	}
	var items []wordField
	var quote byte
	start := 0
	for i := 0; i <= len(raw); i++ {
		if quote != 0 {
			if i == len(raw) || quote == '"' && raw[i] == '\\' {
				return nil, false
			}
			if raw[i] == quote {
				quote = 0
			}
			continue
		}
		if i < len(raw) && raw[i] != ',' {
			switch raw[i] {
			case '\'', '"':
				quote = raw[i]
			case '[', ']', '{', '}', '#':
				return nil, false
			}
			continue
		}
		part := raw[start:i]
		val := strings.Trim(part, " ")
		if val == "" || !closedScalar(val) {
			return nil, false
		}
		items = append(items, wordValue("tag", val, pos+1+start+strings.Index(part, val)))
		start = i + 1
	}
	return items, true
}

func wordValue(kind, value string, pos int) wordField {
	skip := func(reason string) wordField { return wordField{kind: kind, reason: reason} }
	// 引号只能界定字节，不能使网址、链接、路径或不可见字符成为可用属性。
	if strings.ContainsAny(value, "/\\:<>[]@") || strings.Contains(value, ".") {
		return skip("link")
	}
	if len(value) > 512 || kind == "tag" && len(value) > 128 {
		return skip("limit")
	}
	// 语法分隔符只认 ASCII 空格。不能把多字节空白裁去后按引号偏移一字节。
	if strings.TrimSpace(value) != value {
		return skip("complex")
	}
	s, ok := scalar(value)
	if !ok || s != strings.TrimSpace(s) || strings.IndexFunc(s, func(r rune) bool { return !unicode.IsGraphic(r) }) >= 0 {
		return skip("complex")
	}
	if s != value {
		pos++
	} else if strings.Contains(s, " #") || strings.HasPrefix(s, "- ") || strings.HasPrefix(s, "? ") || strings.ContainsAny(s[:1], "%{},") || s == "~" || strings.EqualFold(s, "null") || strings.EqualFold(s, "true") || strings.EqualFold(s, "false") {
		return skip("complex")
	}
	return wordField{kind: kind, text: s, start: pos, end: pos + len(s)}
}
