package library

import (
	"iter"
	"strings"
)

// 导航只认普通文字。围栏内可能是导出的整段原话或用户贴的配置，不能产生标题、标签和跳转。
func prose(body string) iter.Seq[string] {
	return func(yield func(string) bool) {
		fence := ""
		comment := ""
		for line := range strings.SplitSeq(body, "\n") {
			line = strings.TrimSuffix(line, "\r")
			if strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t") {
				continue
			}
			line = strings.TrimLeft(line, " ")
			if fence != "" {
				if strings.HasPrefix(line, fence) && strings.TrimRight(line, fence[:1]+" \t") == "" {
					fence = ""
				}
				continue
			}
			if comment == "" && (strings.HasPrefix(line, "~~~") || strings.HasPrefix(line, "```")) {
				fence = line[:len(line)-len(strings.TrimLeft(line, line[:1]))]
				continue
			}
			line, comment = plainLine(line, comment)
			if line != "" && !yield(line) {
				return
			}
		}
	}
}

// 同一行跳过行内代码，注释在遇到结束标记前跨行生效。无法配对的代码定界符后留空。
func plainLine(line string, comment string) (string, string) {
	if comment == "" && !strings.ContainsAny(line, "`<%") {
		return line, ""
	}
	var out strings.Builder
	for len(line) > 0 {
		if comment != "" {
			_, rest, ok := strings.Cut(line, comment)
			if !ok {
				return out.String(), comment
			}
			line, comment = rest, ""
			out.WriteByte(' ')
			continue
		}
		if strings.HasPrefix(line, "<!--") {
			line = line[4:]
			comment = "-->"
			continue
		}
		if strings.HasPrefix(line, "%%") {
			line, comment = line[2:], "%%"
			continue
		}
		if line[0] == '`' {
			rest := strings.TrimLeft(line, "`")
			close := line[:len(line)-len(rest)]
			_, line, _ = strings.Cut(rest, close)
			out.WriteByte(' ')
			continue
		}
		out.WriteByte(line[0])
		line = line[1:]
	}
	return out.String(), comment
}
