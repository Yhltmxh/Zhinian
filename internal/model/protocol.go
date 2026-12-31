package model

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"mime"
	"strings"
)

const maxCompletion = 512 << 10

// 隔离端只约定一种非流式文本回执。服务元数据不参与任务归属，工具与扩展字段不透传。
type completionEnvelope struct {
	// ID 仅校验非空，不能用服务指定的值查找本机任务。
	ID string `json:"id"`
	// Model 应当与本次批准的模型一致。
	Model string `json:"model"`
	// Object 不接受流式分片。
	Object string `json:"object"`
	// Created 为服务可能返回的时间，不作为本机送达证据。
	Created jsontext.Value `json:"created"`
	// Unknown 收集顶层扩展。出现扩展就拒绝正文，保留同次可独立核实的用量。
	Unknown jsontext.Value `json:",embed"`
	// Choices 单独解码，畸形建议不能抹掉同次可核实的用量。
	Choices jsontext.Value `json:"choices"`
	// Usage 仅交给用量解析器，原字段不持久化。
	Usage jsontext.Value `json:"usage"`
}

type completionChoice struct {
	// Index 必须显式指定且为零。
	Index *int `json:"index"`
	// Finish 只有 stop 可以交付完整文本。
	Finish string `json:"finish_reason"`
	// Message 禁止工具、函数及未知的结构化返回。
	Message struct {
		// Role 不能由模型冒充用户或系统。
		Role string `json:"role"`
		// Content 只受理一段纯文本。
		Content string `json:"content"`
		// Refusal 即使和回答同时出现，也不能交付正文。
		Refusal *string `json:"refusal"`
	} `json:"message"`
}

// 调用者只在完整读完后解码。重定向、服务异常和超时无法证明未送达。
// 错误只返回本机状态，不暴露服务错误页、凭据或模型输出。
func completionReply(status int, media string, raw []byte, model string) Reply {
	bad := Reply{Finish: "malformed"}
	switch status {
	case 429:
		bad.Finish = "limit"
	case 400, 401, 403, 404, 405, 413, 415, 422:
		bad.Finish = "refused"
	case 200:
	default:
		return Reply{Finish: "timeout"}
	}
	if len(raw) > maxCompletion {
		return bad
	}
	typ, params, err := mime.ParseMediaType(media)
	if err != nil || typ != "application/json" || params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8") {
		return bad
	}
	// 明确拒绝仍可能报告用量。只接收本次模型的数字，错误页、原因与额外字段不落盘。
	if status != 200 {
		var failure struct {
			// Model 必须与本次接收方一致。
			Model string `json:"model"`
			// Usage 保留显式零和缺失之间的区别。
			Usage jsontext.Value `json:"usage"`
		}
		if json.Unmarshal(raw, &failure) == nil && failure.Model == model && len(failure.Usage) <= 8192 {
			bad.Usage = string(failure.Usage)
		}
		return bad
	}
	var value completionEnvelope
	if json.Unmarshal(raw, &value) != nil || strings.TrimSpace(value.ID) == "" || value.Model != model || value.Object != "chat.completion" {
		return bad
	}
	if len(value.Usage) <= 8192 {
		bad.Usage = string(value.Usage)
	}
	var created int64
	if len(value.Unknown) != 0 || len(value.Created) != 0 && json.Unmarshal(value.Created, &created) != nil {
		return bad
	}
	var choices []completionChoice
	if json.Unmarshal(value.Choices, &choices, json.RejectUnknownMembers(true)) != nil || len(choices) != 1 {
		return bad
	}
	c := choices[0]
	if c.Index == nil || *c.Index != 0 || c.Message.Role != "assistant" {
		return bad
	}
	switch {
	case c.Message.Refusal != nil || c.Finish == "content_filter":
		bad.Finish = "refused"
	case c.Finish == "length":
		bad.Finish = "length"
	case c.Finish == "stop" && len(c.Message.Content) <= 64<<10 && strings.TrimSpace(c.Message.Content) != "":
		return Reply{Finish: "stop", Content: c.Message.Content, Usage: bad.Usage}
	}
	return bad
}
