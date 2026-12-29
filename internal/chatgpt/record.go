// Package chatgpt 以内容识别用户选择的导出，只产生会话和诊断，不存盘、不联网。
package chatgpt

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
	"unicode"

	"github.com/Yhltmxh/Zhinian/internal/archive"
)

// 未知结构、身份待核对、内容不支持和已知结构损坏分别计数。都不交出半条会话。
type issue int

const (
	complete issue = iota
	invalid
	unknown
	unmatched
	unsupported
)

type conversation struct {
	// Attachments 顶层也可能显式声明附件，不得默认为纯文字会话。
	Attachments []jsontext.Value `json:"attachments"`
	// ID 为 conversation_id 缺失时可核实的备用会话键。
	ID string `json:"id"`
	// ConversationID 两个字段都有值时必须与 ID 一致。
	ConversationID string `json:"conversation_id"`
	// Title 只供用户选择和阅读。
	Title string `json:"title"`
	// Created 延后解释数字或带时区的字符串。
	Created jsontext.Value `json:"create_time"`
	// ProjectID 不以名称、标题或 gizmo_id 代替。
	ProjectID string `json:"project_id"`
	// ProjectName 仅在键和名称齐备时使用。
	ProjectName string `json:"project_name"`
	// Mapping 的遍历顺序不代表对话顺序。
	Mapping map[string]node `json:"mapping"`
	// Current 是导出指向的节点标识，不是消息 ID。
	Current string `json:"current_node"`
}

type node struct {
	// ID 必须与键相同。
	ID string `json:"id"`
	// Parent 指向前一个节点。
	Parent string `json:"parent"`
	// Children 用于双向核实关系，不能拿第一条猜当前分支。
	Children []string `json:"children"`
	// Message 显式 null 只用作开头的空节点。
	Message jsontext.Value `json:"message"`
}

// 接收时一并排除工作台视作空白的 BOM。仅做判断，不能改写有效原文或历史证据。
func blank(text string) bool {
	return strings.TrimFunc(text, func(r rune) bool { return unicode.IsSpace(r) || r == '\ufeff' }) == ""
}

// decode 先区分同一包中的其他数组，再严格核对一条可识别的会话。
func decode(raw []byte, collection, location string) (archive.Input, issue) {
	var empty archive.Input
	var probe struct {
		// Mapping 是典型对话结构的必要字段。
		Mapping jsontext.Value `json:"mapping"`
		// ConversationID 用于辨认映射缺失的损坏会话。
		ConversationID jsontext.Value `json:"conversation_id"`
	}
	if value := jsontext.Value(raw); value.Kind() != '{' {
		if !value.IsValid() {
			return empty, invalid
		}
		return empty, unknown
	}
	if json.Unmarshal(raw, &probe) != nil {
		return empty, invalid
	}
	if len(probe.Mapping) == 0 && len(probe.ConversationID) == 0 {
		return empty, unknown
	}
	var c conversation
	if json.Unmarshal(raw, &c) != nil || len(c.Mapping) == 0 || len(c.Mapping) > 4097 || c.ID != "" && c.ConversationID != "" && c.ID != c.ConversationID {
		return empty, invalid
	}
	if len(c.Attachments) > 0 {
		return empty, unsupported
	}
	if c.ID == "" {
		c.ID = c.ConversationID
	}
	if blank(c.ID) {
		return empty, unmatched
	}
	if blank(c.Title) {
		return empty, invalid
	}
	created, ok := when(c.Created)
	if !ok {
		return empty, invalid
	}
	in := archive.Input{Source: "chatgpt", Collection: collection, Key: c.ID, Title: c.Title, Created: created, Location: location}
	if !blank(c.ProjectID) && !blank(c.ProjectName) {
		in.ProjectKey, in.ProjectName = c.ProjectID, c.ProjectName
	}
	messages, why := c.sequence()
	if why != complete {
		return empty, why
	}
	in.Messages = messages
	if _, err := archive.Identify(in); err != nil {
		return empty, invalid
	}
	return in, complete
}

// sequence 目前只认可完整单路径。遇到缺口、环或分支须整条留待核实，不能拼接互斥答案。
func (c conversation) sequence() ([]archive.Message, issue) {
	key := ""
	roots := 0
	// 先检查所有节点，再判路径。异常原因不能随 map 的遍历顺序改变。
	for id, n := range c.Mapping {
		if id != n.ID || blank(id) || len(id) > 4096 || strings.ContainsRune(id, 0) || len(n.Message) == 0 {
			return nil, invalid
		}
		if n.Parent == "" {
			roots++
			key = id
		}
	}
	if roots != 1 {
		return nil, unmatched
	}
	var result []archive.Message
	var parent, previous string
	for visited := 0; visited < len(c.Mapping); visited++ {
		n, ok := c.Mapping[key]
		if !ok || n.Parent != parent || len(n.Children) > 1 {
			return nil, unmatched
		}
		if n.Message.Kind() == 'n' {
			if visited != 0 {
				return nil, unmatched
			}
		} else {
			msg, why := readMessage(n.Message)
			if why != complete {
				return nil, why
			}
			msg.Parent, msg.Position = previous, len(result)+1
			previous = msg.Key
			result = append(result, msg)
		}
		if len(n.Children) == 0 {
			if visited+1 != len(c.Mapping) || c.Current != "" && c.Current != key {
				return nil, unmatched
			}
			return result, complete
		}
		parent, key = key, n.Children[0]
	}
	return nil, unmatched
}
