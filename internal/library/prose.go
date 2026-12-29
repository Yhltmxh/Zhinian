package library

import (
	"iter"
	"regexp"
	"strings"
)

// 列表标记只可能开启围栏。围栏中的 "- ~~~" 是示例内容，不能把它当成结束。
var listStart = regexp.MustCompile(`^(?:[-+*]|[0-9]{1,9}[.)])[ \t]+`)

func fencePrefix(line string, opening bool) (marker string, depth, extra int) {
	for {
		if strings.HasPrefix(line, ">") {
			depth++
			line = strings.TrimLeft(line[1:], " \t")
			continue
		}
		if opening {
			if prefix := listStart.FindString(line); prefix != "" {
				extra += len(prefix)
				line = line[len(prefix):]
				continue
			}
		}
		return line, depth, extra
	}
}

// 导航只认普通文字。围栏内可能是导出的整段原话或用户贴的配置，不能产生标题、标签和跳转。
func prose(body string, gap byte) iter.Seq[string] {
	return func(yield func(string) bool) {
		fence, closing := "", ""
		quotes, allowance := 0, 0
		for line := range strings.SplitSeq(body, "\n") {
			line = strings.TrimSuffix(line, "\r")
			content := strings.TrimLeft(line, " ")
			if len(line)-len(content) > 3+allowance || strings.HasPrefix(content, "\t") {
				continue
			}
			line = content
			if fence != "" {
				marker, depth, _ := fencePrefix(line, false)
				if depth == quotes && strings.HasPrefix(marker, fence) && strings.Trim(strings.TrimLeft(marker, fence[:1]), " \t") == "" {
					allowance = 0
					fence = ""
				}
				continue
			}
			if strings.HasPrefix(closing, "`") && strings.TrimSpace(line) == "" {
				// 行内代码不跨段落，未配对的开头也不会吞掉下一段。
				closing = ""
			}
			marker, depth, extra := line, 0, 0
			if closing == "" && (strings.Contains(line, "~~~") || strings.Contains(line, "```")) {
				marker, depth, extra = fencePrefix(line, true)
			}
			if closing == "" && (strings.HasPrefix(marker, "~~~") || strings.HasPrefix(marker, "```")) {
				fence = marker[:len(marker)-len(strings.TrimLeft(marker, marker[:1]))]
				quotes, allowance = depth, extra
				continue
			}
			line, closing = plainLine(line, closing, gap)
			if line != "" && !yield(line) {
				return
			}
		}
	}
}

// 限于单行的显式标签及尖括号网址。小于号常出现在技术笔记的比较式中，
// 没有完整标记时不能跳过后面的文字。引号里的大于号也不能提前结束标签。
var inlineMarkup = regexp.MustCompile(`^<(?:[A-Za-z][A-Za-z0-9.+-]*:[^<>\s]+|/?[A-Za-z][A-Za-z0-9-]*(?:\s+[A-Za-z_:][A-Za-z0-9_:.-]*(?:\s*=\s*(?:"[^"<]*"|'[^'<]*'|[^\s<>"'=]+))?)*\s*/?)>`)

// 仅处理可辨认的 HTML 代码或原文区。内容里的 Markdown 标记不能参与导航。
var literalElement = regexp.MustCompile(`(?i)^<(pre|code|script|style|textarea)[\s>]`)
var literalEnd = regexp.MustCompile(`(?i)</(pre|code|script|style|textarea)\s*>`)

func afterElement(line, name string) (string, bool) {
	for {
		end := literalEnd.FindStringSubmatchIndex(line)
		if end == nil {
			return "", false
		}
		if strings.EqualFold(line[end[2]:end[3]], name) {
			return line[end[1]:], true
		}
		line = line[end[1]:]
	}
}

// gap 在属性里按空格分词，提取链接时用正文不允许的零字节隔开隐藏区两侧，防止拼出新目标。
// 代码跨度和注释在遇到结束标记前跨行生效。连续反引号须与开始时的长度一致。
func plainLine(line string, closing string, gap byte) (string, string) {
	if closing == "" && !strings.ContainsAny(line, "`<%") {
		return line, ""
	}
	var out strings.Builder
	for len(line) > 0 {
		if closing != "" {
			if closing[0] == '`' {
				_, rest, ok := strings.Cut(line, "`")
				if !ok {
					return out.String(), closing
				}
				line = strings.TrimLeft(rest, "`")
				if 1+len(rest)-len(line) != len(closing) {
					continue
				}
			} else if closing[0] == '<' {
				rest, ok := afterElement(line, closing[1:])
				if !ok {
					return out.String(), closing
				}
				line = rest
			} else {
				_, rest, ok := strings.Cut(line, closing)
				if !ok {
					return out.String(), closing
				}
				line = rest
			}
			closing = ""
			out.WriteByte(gap)
			continue
		}
		switch {
		case strings.HasPrefix(line, "<!--"):
			line, closing = line[4:], "-->"
		case strings.HasPrefix(line, "%%"):
			line, closing = line[2:], "%%"
		case line[0] == '`':
			rest := strings.TrimLeft(line, "`")
			closing, line = line[:len(line)-len(rest)], rest
		default:
			if line[0] == '<' {
				if tag := inlineMarkup.FindString(line); tag != "" {
					if start := literalElement.FindStringSubmatch(tag); start != nil && !strings.HasSuffix(tag, "/>") {
						line, closing = line[len(tag):], "<"+start[1]
						continue
					}
					if gap != 0 {
						out.WriteString(tag)
						line = line[len(tag):]
						continue
					}
					line = line[len(tag):]
					out.WriteByte(gap)
					continue
				}
			}
			out.WriteByte(line[0])
			line = line[1:]
		}
	}
	return out.String(), closing
}
