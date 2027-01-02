package model

import (
	"encoding/json/v2"
	"errors"
	"net/url"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ErrLength 表示获准的完整请求超过上下文余量或本机编码上限。不能裁剪或拆分后代发。
var ErrLength = errors.New("请减少输入或降低单次输出上限")

type responseOption struct {
	// Type 仅用于固定的关闭思考或 JSON 对象选项，不接受用户自填。
	Type string `json:"type"`
}

// 只编码审批允许的选项和顺序。禁止透传附加参数、工具或账户信息。
type completion struct {
	// Model 是固定接收方的模型名。
	Model string `json:"model"`
	// Messages 已由本用途模板与获准的材料按顺序组装。
	Messages []policy.Message `json:"messages"`
	// MaxTokens 为本次批准的输出上限。
	MaxTokens int `json:"max_tokens"`
	// Stream 仅由通过用途与接收方校验的普通问答开启。
	Stream bool `json:"stream"`
	// Thinking 在 DeepSeek 必须显式关闭。自定义和旧模拟协议不含此键。
	Thinking *responseOption `json:"thinking,omitzero"`
	// Format 只有意图和词条建议收 JSON 对象，问答接收纯文本。
	Format *responseOption `json:"response_format,omitzero"`
}

func (q Request) completionBody(step string, m []policy.Message) (string, error) {
	p := q.Recipient.Profile
	// 不能只依赖工作台预检。最终容量取自本次已核实的模型，防止低容量设置越界。
	if !policy.MessagesFit(m, p.ContextTokens-p.OutputTokens) {
		return "", ErrLength
	}
	packet := completion{Model: p.Name, Messages: m, MaxTokens: p.OutputTokens, Stream: q.Stream}
	if q.Recipient.Mode != "" {
		if p.DeepSeek() {
			packet.Thinking = &responseOption{"disabled"}
		}
		if step != policy.Ask {
			packet.Format = &responseOption{"json_object"}
		}
	}
	raw, err := json.Marshal(packet)
	if err != nil {
		return "", ErrInvalid
	}
	if len(raw) > 256<<10 {
		return "", ErrLength
	}
	return string(raw), nil
}

// 只在隔离模式用本机接收端，不能靠普通设置启用。审核和交接都从获准的字段重新编码。
func (q Request) freezeMessages(plan policy.ModelPlan, messages []policy.Message) (policy.ModelPlan, string, error) {
	body, err := q.completionBody(plan.Step(), messages)
	if err != nil {
		return policy.ModelPlan{}, "", err
	}
	if q.Recipient.Mode != "" {
		// 和预览使用同一编码规则，每次批准还要绑定最终字节。普通模式无法用演示批准获得传输。
		plan = plan.Completion(q.Recipient.Mode, hashBytes([]byte(body)))
	} else if q.loopback {
		u, err := url.Parse(q.Recipient.Profile.Endpoint)
		if err != nil || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.Path != "/v1/chat/completions" {
			return policy.ModelPlan{}, "", ErrInvalid
		}
		plan = plan.Loopback(hashBytes([]byte(body)))
	}
	return plan, body, nil
}
