// Package library 负责主库发现、笔记身份与整文件保护。只读识别不修改源文件。
package library

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Metadata 只包含从磁盘原文读出的导航信息。不能用它重建文件或证明归属。
type Metadata struct {
	// Title 优先用简单标题属性，其次一级标题，最后用文件名。
	Title string `json:"title"`
	// Domain 取 domain 或所在的顶层目录。根级笔记可以未分类。
	Domain string `json:"domain,omitzero"`
	// Tags 是顺序去重的简单标签。
	Tags []string `json:"tags"`
	// Aliases 是用户定义的别名，仅供提示。
	Aliases []string `json:"aliases"`
	// ID 是可选 zn_id 诊断线索，缺失或无法确认时不返回。
	ID string `json:"znId,omitzero"`
	// Uncertain 表示属性区不完整、目标字段冲突或格式超出可识别范围。
	Uncertain bool `json:"uncertain,omitzero"`
}

var noteID = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,95}$`)
var inlineTag = regexp.MustCompile(`(?:^|[[:space:]])#([\pL\pN\pM/_-]+)`)

const maxHeader = 64 << 10

// 只提取展示所需的有限字段。所有字节及未知语法仍以磁盘原件为准。
func metadata(file, text string) Metadata {
	fields, body, ok := splitHeader(text)
	var result Metadata
	if !ok || !result.properties(fields) {
		result = Metadata{Uncertain: true}
	}
	if result.Domain == "" {
		if dir, _, nested := strings.Cut(file, "/"); nested {
			result.Domain = dir
		}
	}
	for line := range prose(body) {
		if result.Title == "" && strings.HasPrefix(line, "# ") {
			title := strings.TrimSpace(line[2:])
			if simpleText(title) {
				result.Title = title
			}
		}
		for _, match := range inlineTag.FindAllStringSubmatch(line, 65) {
			tag := match[1]
			if len(tag) <= 128 && strings.IndexFunc(tag, unicode.IsLetter) >= 0 {
				result.Tags = unique(result.Tags, tag)
			}
		}
	}
	if result.Title == "" {
		base := path.Base(file)
		result.Title = strings.TrimSuffix(base, path.Ext(base))
	}
	return result
}

func unique(values []string, value string) []string {
	if len(values) < 64 && !slices.Contains(values, value) {
		return append(values, value)
	}
	return values
}

func simpleText(value string) bool {
	return value != "" && len(value) <= 512 && utf8.ValidString(value) && strings.IndexFunc(value, unicode.IsControl) < 0
}

// 只有文件开头的完整属性区才有意义。没有结束标志时不能把里面的文字认作正文链接。
func splitHeader(text string) (fields, body string, ok bool) {
	text = strings.TrimPrefix(text, "\ufeff")
	first, rest, newline := strings.Cut(text, "\n")
	if strings.TrimSuffix(first, "\r") != "---" {
		return "", text, true
	}
	if !newline {
		return "", "", false
	}
	left := rest
	for len(rest)-len(left) <= maxHeader {
		line, next, more := strings.Cut(left, "\n")
		if strings.TrimSuffix(line, "\r") == "---" {
			return rest[:len(rest)-len(left)], next, true
		}
		if !more {
			break
		}
		left = next
	}
	return "", "", false
}

// 不展开 YAML 引用、类型和多行值。复杂值整体交还用户核对，尤其不能猜 zn_id。
func scalar(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if !simpleText(s) {
		return "", false
	}
	if s[0] == '\'' || s[0] == '"' {
		if len(s) < 3 || s[len(s)-1] != s[0] || strings.ContainsAny(s[1:len(s)-1], s[:1]+"\\") {
			return "", false
		}
		s = s[1 : len(s)-1]
		return s, strings.TrimSpace(s) != ""
	}
	return s, !strings.ContainsAny(s, "[]{}\\\"'") && !strings.ContainsAny(s[:1], "#*!&|>@`") && !strings.Contains(s, ": ")
}

func (m *Metadata) list(name, value string) bool {
	str, ok := scalar(value)
	if !ok {
		return false
	}
	if name == "tags" {
		str = strings.TrimPrefix(str, "#")
		if str == "" || len(str) > 128 || len(m.Tags) >= 64 {
			return false
		}
		m.Tags = unique(m.Tags, str)
	} else {
		if len(m.Aliases) >= 64 {
			return false
		}
		m.Aliases = unique(m.Aliases, str)
	}
	return true
}

// 不解释未知字段，但须能确定它的边界。未闭合的引号或集合可能吞掉下一行的编号。
func boundedProperty(value string) bool {
	switch value {
	case "", ">", ">-", ">+", "|", "|-", "|+", "[]", "{}":
		return true
	}
	if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
		for part := range strings.SplitSeq(value[1:len(value)-1], ",") {
			if _, ok := scalar(part); !ok {
				return false
			}
		}
		return true
	}
	_, ok := scalar(value)
	return ok
}

func (m *Metadata) properties(fields string) bool {
	seen := make(map[string]bool)
	list := ""
	unknown := false
	for line := range strings.SplitSeq(fields, "\n") {
		raw := strings.TrimSpace(line)
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		if before, _, found := strings.Cut(raw, " #"); found {
			raw = strings.TrimSpace(before)
		}
		if list != "" && strings.HasPrefix(raw, "- ") {
			if !m.list(list, raw[2:]) {
				return false
			}
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			if !unknown {
				return false
			}
			continue
		}
		list = ""
		key, value, ok := strings.Cut(raw, ":")
		if !ok || value != "" && value[0] != ' ' && value[0] != '\t' {
			return false
		}
		key = strings.TrimSpace(key)
		if key == "" || strings.ContainsAny(key, "\"'[]{}\\\\&*!") {
			return false
		}
		unknown = false
		value = strings.TrimSpace(value)
		switch key {
		case "title", "zn_id", "tags", "aliases", "domain":
			if seen[key] {
				return false
			}
			seen[key] = true
		default:
			if !boundedProperty(value) {
				return false
			}
			unknown = true
			continue
		}
		if key == "tags" || key == "aliases" {
			if value == "" {
				list = key
				continue
			}
			if value[0] == '[' && strings.HasSuffix(value, "]") {
				value = strings.TrimSpace(value[1 : len(value)-1])
				if value == "" {
					continue
				}
				for v := range strings.SplitSeq(value, ",") {
					if !m.list(key, v) {
						return false
					}
				}
			} else if !m.list(key, value) {
				return false
			}
			continue
		}
		v, ok := scalar(value)
		if !ok {
			return false
		}
		switch key {
		case "title":
			m.Title = v
		case "domain":
			m.Domain = v
		case "zn_id":
			// 引号内的空格是原值的一部分。未加引号的布尔值和空值不能作稳定编号。
			if !noteID.MatchString(v) || v == value && (strings.EqualFold(v, "null") || strings.EqualFold(v, "true") || strings.EqualFold(v, "false")) {
				return false
			}
			m.ID = v
		}
	}
	return true
}
