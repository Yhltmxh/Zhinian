package model

import (
	"encoding/json/v2"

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
	raw, err := json.Marshal(completion{Model: p.Name, Messages: m, MaxTokens: p.OutputTokens})
	if err != nil || len(raw) > 256<<10 {
		return "", ErrInvalid
	}
	return string(raw), nil
}
