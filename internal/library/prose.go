package library

import (
	"iter"
	"regexp"
	"strings"
)

// 导航只认普通文字。围栏内可能是导出的整段原话或用户贴的配置，不能产生标题、标签和跳转。
func prose(body string, gap byte) iter.Seq[string] {
	return func(yield func(string) bool) {
		fence, closing := "", ""
		quotes := 0
		for line := range strings.SplitSeq(body, "\n") {
			line = strings.TrimSuffix(line, "\r")
			if strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t") {
				continue
			}
			line = strings.TrimLeft(line, " ")
			marker, depth := line, 0
			for strings.HasPrefix(marker, ">") {
				depth++
				marker = strings.TrimLeft(marker[1:], " ")
			}
			if fence != "" {
				if depth == quotes && strings.HasPrefix(marker, fence) && strings.Trim(strings.TrimLeft(marker, fence[:1]), " \t") == "" {
					fence = ""
				}
				continue
			}
			if strings.HasPrefix(closing, "`") && strings.TrimSpace(line) == "" {
				// 行内代码不跨段落，未配对的开头也不会吞掉下一段。
				closing = ""
			}
			if closing == "" && (strings.HasPrefix(marker, "~~~") || strings.HasPrefix(marker, "```")) {
				fence = marker[:len(marker)-len(strings.TrimLeft(marker, marker[:1]))]
				quotes = depth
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
			if gap == 0 && line[0] == '<' {
				if tag := inlineMarkup.FindString(line); tag != "" {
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
