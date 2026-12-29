package chatgpt

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strconv"
	"strings"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/archive"
)

type author struct {
	// Role 只有明确的 user 和 assistant 可用于区分建议与决定。
	Role string `json:"role"`
}

type message struct {
	// Attachments 与 metadata 内的附件声明同样处理。
	Attachments []jsontext.Value `json:"attachments"`
	// ID 是原消息的上游键，与外层节点标识分开。
	ID string `json:"id"`
	// Created 缺失时不能补会话开始或导入时刻。
	Created jsontext.Value `json:"create_time"`
	// Author 只取可核实角色。
	Author author `json:"author"`
	// Content 区分纯文本和代码，不解析其中的活动内容。
	Content content `json:"content"`
	// Metadata 发现附件时整条隔离，不能把文字部分冒充完整消息。
	Metadata metadata `json:"metadata"`
}

type metadata struct {
	// Attachments 不打开外部文件或链接。
	Attachments []jsontext.Value `json:"attachments"`
}

type content struct {
	// Attachments 即使有纯文本段，也不能丢掉其余材料。
	Attachments []jsontext.Value `json:"attachments"`
	// Kind 是来源声明的内容结构。
	Kind string `json:"content_type"`
	// Parts 暂只接受单段纯文本。
	Parts []jsontext.Value `json:"parts"`
	// Text 用于代码，缩进和末尾换行都属于原话。
	Text string `json:"text"`
}

func readMessage(raw jsontext.Value) (archive.Message, issue) {
	var m message
	if json.Unmarshal(raw, &m) != nil {
		return archive.Message{}, invalid
	}
	if blank(m.ID) {
		return archive.Message{}, unmatched
	}
	if len(m.Metadata.Attachments) > 0 || len(m.Attachments) > 0 || len(m.Content.Attachments) > 0 {
		return archive.Message{}, unsupported
	}
	at, ok := when(m.Created)
	if !ok {
		return archive.Message{}, invalid
	}
	msg := archive.Message{Key: m.ID, At: at, Role: m.Author.Role}
	switch m.Content.Kind {
	case "text":
		if len(m.Content.Parts) == 0 {
			return archive.Message{}, invalid
		}
		if len(m.Content.Parts) != 1 || m.Content.Text != "" || m.Content.Parts[0].Kind() != '"' {
			return archive.Message{}, unsupported
		}
		if json.Unmarshal(m.Content.Parts[0], &msg.Text) != nil {
			return archive.Message{}, invalid
		}
	case "code":
		if len(m.Content.Parts) > 0 {
			return archive.Message{}, unsupported
		}
		msg.Text = m.Content.Text
	case "":
		return archive.Message{}, invalid
	default:
		return archive.Message{}, unsupported
	}
	if blank(msg.Text) {
		return archive.Message{}, invalid
	}
	if msg.Role != "user" && msg.Role != "assistant" {
		msg.Role = "unknown"
	}
	return msg, complete
}

// when 不经过浮点数。字符串按原时区保留，由 archive 校验，数字只接受秒与最多九位小数。
func when(v jsontext.Value) (string, bool) {
	switch v.Kind() {
	case 0, 'n':
		return "", true
	case '"':
		var s string
		if json.Unmarshal(v, &s) != nil || s == "" {
			return "", false
		}
		return s, true
	case '0':
		whole, fraction, _ := strings.Cut(string(v), ".")
		sec, err := strconv.ParseInt(whole, 10, 64)
		if err != nil || sec < -62167219200 || sec > 253402300799 || len(fraction) > 9 || strings.ContainsAny(fraction, "eE") {
			return "", false
		}
		nsec, err := strconv.ParseInt(fraction+strings.Repeat("0", 9-len(fraction)), 10, 64)
		if err != nil {
			return "", false
		}
		if whole[0] == '-' {
			nsec = -nsec
		}
		return time.Unix(sec, nsec).UTC().Format(time.RFC3339Nano), true
	default:
		return "", false
	}
}
