// Package app 组织知年业务操作，页面与后台使用同一入口。
package app

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strings"
)

// Message 是演示格式中的一条原话，按输入顺序展示。
type Message struct {
	// Role 仅接受 user 和 assistant，避免将其他角色归给用户。
	Role string `json:"role"`
	// Text 保留首尾空白，按纯文本显示。
	Text string `json:"text"`
}

// Conversation 是一条合成会话，没有上游身份或存储授权。
type Conversation struct {
	// Title 只作展示，不单独用于判重。
	Title string `json:"title"`
	// Messages 按发生顺序排列，至少一条。
	Messages []Message `json:"messages"`
}

// Inspection 只反映本次内存预检，不代表已经归档。
type Inspection struct {
	// Ready 每份有效样本仅列第一次出现的会话。
	Ready []Conversation `json:"ready"`
	// Duplicates 记录有效副本数。
	Duplicates int `json:"duplicates"`
	// Invalid 记录不符合演示格式的条数。
	Invalid int `json:"invalid"`
}

// InspectDemo 只在内存核对合成会话数组，无法分条时拒绝整批。
func InspectDemo(data []byte) (Inspection, error) {
	var conversations []jsontext.Value
	if len(data) > 1<<20 || json.Unmarshal(data, &conversations) != nil || len(conversations) == 0 || len(conversations) > 1000 {
		return Inspection{}, errors.New("演示格式不符")
	}
	var result Inspection
	seen := make(map[string]bool)
	for _, raw := range conversations {
		var c Conversation
		// 字段异常只影响所在会话，不能把半段原话当成可用证据。
		if json.Unmarshal(raw, &c, json.RejectUnknownMembers(true)) != nil || !c.valid() {
			result.Invalid++
			continue
		}
		// 按固定字段编码比对，忽略 JSON 包装空白，保留原文缩进。
		key, err := json.Marshal(c)
		if err != nil {
			return Inspection{}, err
		}
		if seen[string(key)] {
			result.Duplicates++
			continue
		}
		seen[string(key)] = true
		result.Ready = append(result.Ready, c)
	}
	return result, nil
}

func (c Conversation) valid() bool {
	if strings.TrimSpace(c.Title) == "" || len(c.Messages) == 0 {
		return false
	}
	for _, m := range c.Messages {
		if m.Role != "user" && m.Role != "assistant" || strings.TrimSpace(m.Text) == "" {
			return false
		}
	}
	return true
}
