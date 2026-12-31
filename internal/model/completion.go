package model

import (
	"encoding/json/v2"
	"net/url"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 只编码审批允许的选项和顺序。禁止透传附加参数、工具或账户信息。
type completion struct {
	// Model 是固定接收方的模型名。
	Model string `json:"model"`
	// Messages 已由本用途模板与获准的材料按顺序组装。
	Messages []policy.Message `json:"messages"`
	// MaxTokens 为本次批准的输出上限。
	MaxTokens int `json:"max_tokens"`
	// Stream 固定关闭，只接收一次完整回执。
	Stream bool `json:"stream"`
}

func completionBody(p Profile, m []policy.Message) (string, error) {
	// 不能只依赖工作台预检。最终容量取自本次已核实的模型，防止低容量设置越界。
	if !policy.MessagesFit(m, p.ContextTokens-p.OutputTokens) {
		return "", ErrInvalid
	}
	raw, err := json.Marshal(completion{Model: p.Name, Messages: m, MaxTokens: p.OutputTokens})
	if err != nil || len(raw) > 256<<10 {
		return "", ErrInvalid
	}
	return string(raw), nil
}

// 只在隔离模式用本机接收端，不能靠普通设置启用。审核和交接都从获准的字段重新编码。
func (q Request) freezeMessages(plan policy.ModelPlan, messages []policy.Message) (policy.ModelPlan, string, error) {
	body, err := completionBody(q.Recipient.Profile, messages)
	if err != nil {
		return policy.ModelPlan{}, "", err
	}
	if q.loopback {
		u, err := url.Parse(q.Recipient.Profile.Endpoint)
		if err != nil || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.Path != "/v1/chat/completions" {
			return policy.ModelPlan{}, "", ErrInvalid
		}
		plan = plan.Loopback(hashBytes([]byte(body)))
	}
	return plan, body, nil
}
