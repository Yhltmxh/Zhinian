package archive

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"html"
	"strconv"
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

// ReadingTitle 只还原能按阅读版标题规则原样往返的字符引用。输入必须来自
// 已关联文件的正文一级标题，不能用于人工属性、文件名或原始证据。
func ReadingTitle(heading string) string {
	text := html.UnescapeString(heading)
	if text != heading && inline(text) == heading {
		return text
	}
	return heading
}

// Markdown 的界符要长于原话或标识中任何连续的同类符号。
func fence(s string, marker rune, minimum int) string {
	width, run := minimum, 0
	for _, r := range s {
		if r == marker {
			run++
			width = max(width, run+1)
		} else {
			run = 0
		}
	}
	return strings.Repeat(string(marker), width)
}

func writeText(out *bytes.Buffer, text string) {
	wrap := fence(text, '~', 3)
	fmt.Fprintf(out, "%stext\n%s\n%s\n\n", wrap, text, wrap)
}

const currentSchema = 4

// 消息键可占据大部分证据空间。按字符写实体会让合法输入超出发布上限，
// 新格式用带引号的单行代码保留空白差异，界符长于键内的反引号串。
func messageKey(schema int, key string) string {
	if schema < 3 {
		return inline(key)
	}
	wrap := fence(key, '`', 1)
	quoted := strconv.Quote(key)
	// 单个 DEL 会展开成四字节。超过三倍再用标明格式的可逆编码，给增量出处留空间。
	if schema >= 4 && len(quoted)+2*len(wrap) > 3*len(key)+4 {
		return "（Base64URL）`" + base64.RawURLEncoding.EncodeToString([]byte(key)) + "`"
	}
	return wrap + quoted + wrap
}

// 文件字节必须由登记意图时的格式决定，避免升级令已确认或仅暂存的阅读版失效。
func readingCopy(in Input, ref Ref, schema int, d *delta) []byte {
	body := render(in, ref, schema, d)
	// 前三版在登记文件意图前就拒绝超过 8 MiB 的阅读版。此时只可能留有归档证据。
	// 把当年的上限和补办格式固定下来，日后调整容量时仍能同样核对暂存与回执。
	if schema < 4 && len(body) > 8<<20 {
		return render(in, ref, 4, d)
	}
	return body
}

func render(in Input, ref Ref, schema int, d *delta) []byte {
	var out bytes.Buffer
	fmt.Fprintf(&out, "# %s\n\n", inline(in.Title))
	// 临时位置仅留在私有证据。换批重授后补写时，不能把前一次的位置带入新发布的文件。
	source := "内置样本"
	if in.Source == "chatgpt" {
		source = "ChatGPT"
	}
	fmt.Fprintf(&out, "原始对话 · %s · %s / %s\n\n", source, inline(in.Source), inline(in.Collection))
	if schema == 1 {
		fmt.Fprintf(&out, "会话 %s · 版本 1 · 来源标识 %s\n\n", ref.ID, inline(in.Key))
	} else if in.Key == "" {
		fmt.Fprintf(&out, "会话 %s · 来源会话键未提供，仅按完整快照归档\n\n原文版本 %s\n\n", ref.ID, ref.Version)
	} else {
		fmt.Fprintf(&out, "会话 %s · 来源标识 %s\n\n原文版本 %s\n\n", ref.ID, inline(in.Key), ref.Version)
	}
	if in.Created != "" {
		fmt.Fprintf(&out, "会话开始于 %s\n\n", in.Created)
	}
	if in.ProjectKey != "" {
		fmt.Fprintf(&out, "来源项目 %s · %s\n\n", inline(in.ProjectName), inline(in.ProjectKey))
	} else if in.Source == "chatgpt" {
		out.WriteString("来源项目未归类\n\n")
	}
	if d != nil {
		kind := "并列版本 · 先后待核对"
		if d.Relation == "append" {
			kind = "追加记录"
		}
		fmt.Fprintf(&out, "%s · 比照版本 %s\n\n", kind, d.Basis)
		fmt.Fprintf(&out, "首份对话.md · %s\n\n", d.First)
		out.WriteString("其余文件名为 V 加版本指纹和 .md。先列变化，再列沿用项，序号按本次导出排列。\n\n")
	}
	var positions map[string]int
	if b := in.Branch; b != nil {
		positions = make(map[string]int, len(in.Messages))
		for _, m := range in.Messages {
			positions[m.Key] = m.Position
		}
		out.WriteString("各条按上文定位。不同分支的相邻回复不能连读。\n\n")
		if b.Tip == "" {
			fmt.Fprintf(&out, "分支未知 · 仅归档 · %d 处缺口，待核对\n\n", len(b.Gaps))
			if b.Declared != "" {
				if schema == 1 {
					fmt.Fprintf(&out, "导出指向消息 %s，完整路径未核实。\n\n", messageKey(schema, b.Declared))
				} else {
					fmt.Fprintf(&out, "导出指向第 %d 条 · 消息 %s，完整路径未核实。\n\n", positions[b.Declared], messageKey(schema, b.Declared))
				}
			}
		} else if schema == 1 {
			fmt.Fprintf(&out, "导出选中路径止于消息 %s\n\n", messageKey(schema, b.Tip))
		} else {
			fmt.Fprintf(&out, "导出选中路径止于第 %d 条 · 消息 %s\n\n", positions[b.Tip], messageKey(schema, b.Tip))
		}
	}
	for _, i := range readingOrder(len(in.Messages), d) {
		m := in.Messages[i]
		at := m.At
		if at == "" {
			at = "未提供时间"
		}
		fmt.Fprintf(&out, "## %d · %s\n\n%s · 消息 %s\n\n", m.Position, speaker(m.Role), at, messageKey(schema, m.Key))
		if positions != nil {
			if m.Parent == "" {
				out.WriteString("可见起点\n\n")
			} else {
				fmt.Fprintf(&out, "上文为第 %d 条\n\n", positions[m.Parent])
			}
		}
		if d != nil {
			entry := d.Order[i]
			fmt.Fprintf(&out, "%s · 消息版本 %s\n\n", messageChange(entry.Change), entry.Version)
			if entry.From != "" {
				fmt.Fprintf(&out, "沿用原话 · 见本会话版本 %s 第 %d 条\n\n", entry.From, entry.Position)
				continue
			}
		}
		writeText(&out, m.Text)
	}
	return out.Bytes()
}

// 先展示变更，方便在长对话中直接查看少量追加内容。保留各组内的原顺序。
func readingOrder(count int, d *delta) []int {
	order := make([]int, 0, count)
	for i := range count {
		if d == nil || d.Order[i].Change != "same" {
			order = append(order, i)
		}
	}
	if d != nil {
		for i, part := range d.Order {
			if part.Change == "same" {
				order = append(order, i)
			}
		}
	}
	return order
}

func messageChange(change string) string {
	switch change {
	case "added":
		return "新增"
	case "revised":
		return "修订"
	case "moved":
		return "上文有变"
	default:
		return "内容未变"
	}
}
