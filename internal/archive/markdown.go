package archive

import (
	"bytes"
	"fmt"
	"strings"
	"unicode"
)

func speaker(role string) string {
	switch role {
	case "user":
		return "用户"
	case "assistant":
		return "助手"
	case "unknown":
		return "未知角色"
	default:
		return ""
	}
}

// 在标题和定位行中把标记符号编码为字符引用，防止导入内容引入图片、链接或新的块。
func inline(s string) string {
	var out strings.Builder
	for _, r := range s {
		switch {
		case unicode.IsSpace(r):
			out.WriteByte(' ')
		case unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("-·，。？！：、（）", r):
			out.WriteRune(r)
		default:
			fmt.Fprintf(&out, "&#%d;", r)
		}
	}
	return out.String()
}

// Markdown 的围栏必须长于原话中任何连续波浪号，保留原文中嵌套的代码与换行。
func writeText(out *bytes.Buffer, text string) {
	width, run := 3, 0
	for _, r := range text {
		if r == '~' {
			run++
			width = max(width, run+1)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("~", width)
	fmt.Fprintf(out, "%stext\n%s\n%s\n\n", fence, text, fence)
}

// 阅读版可独立打开，原话的精确字节与角色仍以私有证据为准。
func markdown(in Input, ref Ref) []byte {
	var out bytes.Buffer
	fmt.Fprintf(&out, "# %s\n\n", inline(in.Title))
	// 临时位置仅留在私有证据。换批重授后补写时，不能把前一次的位置带入新发布的文件。
	source := "内置样本"
	if in.Source == "chatgpt" {
		source = "ChatGPT"
	}
	fmt.Fprintf(&out, "原始对话 · %s · %s / %s\n\n", source, inline(in.Source), inline(in.Collection))
	fmt.Fprintf(&out, "会话 %s · 版本 1 · 来源标识 %s\n\n", ref.ID, inline(in.Key))
	if in.Created != "" {
		fmt.Fprintf(&out, "会话开始于 %s\n\n", in.Created)
	}
	if in.ProjectKey != "" {
		fmt.Fprintf(&out, "来源项目 %s · %s\n\n", inline(in.ProjectName), inline(in.ProjectKey))
	} else if in.Source == "chatgpt" {
		out.WriteString("来源项目未归类\n\n")
	}
	for _, m := range in.Messages {
		at := m.At
		if at == "" {
			at = "未提供时间"
		}
		fmt.Fprintf(&out, "## %d · %s\n\n%s · 消息 %s\n\n", m.Position, speaker(m.Role), at, inline(m.Key))
		writeText(&out, m.Text)
	}
	return out.Bytes()
}
