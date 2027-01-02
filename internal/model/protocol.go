package model

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"mime"
	"regexp"
	"strings"
)

const maxCompletion = 512 << 10

// 仅用于关联原尝试，禁止以响应内容充当文件名、任务号或后续请求参数。
var serviceID = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._:-]{0,127}$`)

// 只有本机试验约定的序号可原样展示，普通字符串即使符合服务标识语法也不能回显。
var trialNumber = regexp.MustCompile(`^trial-request-[1-9][0-9]{0,17}$`)

// 完整回执与流式分片共用外层结构，分别核验类型和选项。服务元数据不参与任务归属。
type completionEnvelope struct {
	// ID 核对长度和字符，不能用服务指定的值查找本机任务。
	ID jsontext.Value `json:"id"`
	// Model 应当与本次批准的模型一致。
	Model string `json:"model"`
	// Object 必须与本次批准的返回格式一致。
	Object jsontext.Value `json:"object"`
	// Created 为服务可能返回的时间，不作为本机送达证据。
	Created jsontext.Value `json:"created"`
	// Fingerprint 是可选服务元数据，不作为服务身份或授权依据。
	Fingerprint jsontext.Value `json:"system_fingerprint"`
	// Tier 是自定义服务的可选层级标记，不参与计费或授权。
	Tier jsontext.Value `json:"service_tier"`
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
	// Logprobs 仅接受可空的对象，内容不交给调用者。
	Logprobs jsontext.Value `json:"logprobs"`
	// Message 按批准模板分别验证文本和词典工具请求，拒绝未知字段。
	Message struct {
		// Role 不能由模型冒充用户或系统。
		Role string `json:"role"`
		// Content 只受理一段纯文本。
		Content string `json:"content"`
		// Reasoning 只在解码时识别并丢弃，永不作为正文或历史的一部分。
		Reasoning *string `json:"reasoning_content"`
		// Tools 仅本轮批准了词典工具时允许返回一次调用。自定义文本服务只允许空占位。
		Tools jsontext.Value `json:"tool_calls"`
		// Function 只允许缺省或 null。
		Function jsontext.Value `json:"function_call"`
		// Annotations 非空时正文不再是可独立核对的纯文本。
		Annotations jsontext.Value `json:"annotations"`
		// Refusal 即使和回答同时出现，也不能交付正文。
		Refusal *string `json:"refusal"`
	} `json:"message"`
}

// 调用者只在完整读完后解码。重定向、服务异常和超时无法证明未送达。
// 错误只返回本机状态，不暴露服务错误页、凭据或模型输出。
// 只按批准的接收方选择解析选项，响应本身不能放宽预设的校验。
func (p Profile) readReply(status int, media string, raw []byte) Reply {
	return p.readCompletion(status, media, raw, false)
}

func (p Profile) readCompletion(status int, media string, raw []byte, tools bool) Reply {
	bad := Reply{Finish: "malformed"}
	switch status {
	case 429:
		bad.Finish, bad.reason = "limit", "rate"
	case 401:
		bad.Finish, bad.reason = "refused", "auth"
	case 402:
		bad.Finish, bad.reason = "refused", "balance"
	case 400, 403, 404, 405, 413, 415, 422:
		bad.Finish = "refused"
	case 200:
	default:
		bad.Finish = "timeout"
		if status != 408 && (status < 500 || status >= 600) {
			return bad
		}
	}
	if len(raw) > maxCompletion {
		return bad
	}
	typ, params, err := mime.ParseMediaType(media)
	if err != nil || typ != "application/json" || params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8") {
		return bad
	}
	var value completionEnvelope
	if json.Unmarshal(raw, &value) != nil || value.Model != p.Name {
		return bad
	}
	// 失败状态不交付回答。送达不明时只有完整的响应身份才能归属用量。
	// 明确拒绝的错误对象可省去 id 和 object，但若提供就必须合法。
	complete := status == 200 || bad.Finish == "timeout"
	var id, object string
	if (complete || len(value.ID) != 0) && (json.Unmarshal(value.ID, &id) != nil || !serviceID.MatchString(id)) ||
		(complete || len(value.Object) != 0) && (json.Unmarshal(value.Object, &object) != nil || object != "chat.completion") {
		return bad
	}
	if id != "" {
		bad.responseID = hashBytes([]byte(id))
	}
	if len(value.Usage) <= 8192 {
		bad.Usage = string(value.Usage)
	}
	if status != 200 {
		return bad
	}
	// 可选元数据不参与归属。结构不合法时仍保留同一回执中可信的三项用量。
	if !value.validMetadata(p.Custom) {
		return bad
	}
	var choices []completionChoice
	if json.Unmarshal(value.Choices, &choices, json.RejectUnknownMembers(true)) != nil || len(choices) != 1 {
		return bad
	}
	c := choices[0]
	m := c.Message
	if !tools && !emptyExtension(m.Tools, p.Custom) || !emptyExtension(m.Annotations, p.Custom) || len(m.Function) != 0 && (!p.Custom || m.Function.Kind() != 'n') {
		return bad
	}
	if c.Logprobs.Kind() != 0 && c.Logprobs.Kind() != 'n' && c.Logprobs.Kind() != '{' || c.Index == nil || *c.Index != 0 || c.Message.Role != "assistant" {
		return bad
	}
	switch {
	case c.Message.Refusal != nil || c.Finish == "content_filter":
		bad.Finish = "refused"
	case c.Finish == "length":
		bad.Finish = "length"
	case tools:
		// 纯文本即便恰好长得像函数回执，也只能作为说明展示。不得把原文交给工具执行器。
		if p.DeepSeek() && c.Finish == "stop" && len(m.Tools) == 0 && len(m.Content) <= 64<<10 && strings.TrimSpace(m.Content) != "" && !strings.ContainsRune(m.Content, 0) {
			if text, err := json.Marshal(map[string]string{"text": m.Content}); err == nil && len(text) <= 64<<10 {
				bad.Finish, bad.Content = "stop", string(text)
			}
		}
		if p.DeepSeek() && c.Finish == "tool_calls" && m.Content == "" {
			if content := toolReply(m.Tools); content != "" {
				bad.Finish, bad.Content = "stop", content
			}
		}
	case c.Finish == "stop" && len(c.Message.Content) <= 64<<10 && strings.TrimSpace(c.Message.Content) != "" && !strings.ContainsRune(c.Message.Content, 0):
		bad.Finish, bad.Content = "stop", c.Message.Content
	}
	return bad
}

func (value completionEnvelope) validMetadata(custom bool) bool {
	if k := value.Fingerprint.Kind(); k != 0 && k != 'n' && k != '"' {
		return false
	}
	if k := value.Tier.Kind(); k != 0 && (!custom || k != 'n' && k != '"') {
		return false
	}
	var created int64
	return len(value.Unknown) == 0 && (len(value.Created) == 0 || json.Unmarshal(value.Created, &created) == nil)
}

// 仅兼容显式的空列表或 null。按 JSON 类型判断，不能吞掉非空工具、批注和其他结构化内容。
func emptyExtension(raw jsontext.Value, custom bool) bool {
	if len(raw) == 0 {
		return true
	}
	if !custom {
		return false
	}
	if raw.Kind() == 'n' {
		return true
	}
	var items []jsontext.Value
	return raw.Kind() == '[' && json.Unmarshal(raw, &items) == nil && len(items) == 0
}
