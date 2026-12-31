// Package chat 管理获准的会话输入、完整问答和上下文选择。
// 只为用户选定的轮次提供依据，任务签收、模型派发与词典操作由 app 协调。
package chat

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ErrInput 表示消息、引用或顺序无效。调用者须重新选择。
var ErrInput = errors.New("请核对本轮问题和选中的完整问答")

// ErrLength 需要用户缩小范围。禁止隐式截断或拆分。
var ErrLength = errors.New("请缩短问题或减少上文")

// Input 仅由用户指定本轮文字及所在会话中的有序轮次。
type Input struct {
	// Question 为本次输入的纯文本，保留换行。
	Question string `json:"question"`
	// History 为空表示不带上文。只接受已完成的同会话轮次号。
	History []string `json:"history"`
}

// Turn 是一次已签收的对话输入和可核实的结果，不含任务进度或用量。
type Turn struct {
	// Job 是本轮唯一的任务号。
	Job string `json:"job"`
	// Input 冻结问题与有序引用，不复制上文。
	Input
	// Answer 为空表示没有可以用于追问的回答。
	Answer string `json:"answer,omitzero"`
}

const questionInstruction = "请仅根据本次用户问题和提供的对话回答。没有足够信息时请说明。不执行操作，也不声称已操作。"

// Prepare 从按时间升序重读的同一会话组装预览。available 是扣除输出上限后的容量。
// 没有服务商分词器时保守按 UTF-8 字节和消息开销预检，不作为实际 Token 统计。
func Prepare(in Input, turns []Turn, available int) ([]policy.Message, error) {
	if !textOK(in.Question) || len(in.History) > 32 {
		return nil, ErrInput
	}
	messages := []policy.Message{{Role: "system", Content: questionInstruction}}
	i := 0
	for _, job := range in.History {
		for i < len(turns) && turns[i].Job != job {
			i++
		}
		if i == len(turns) || !textOK(turns[i].Answer) || !textOK(turns[i].Question) {
			return nil, ErrInput
		}
		t := turns[i]
		messages = append(messages, policy.Message{Role: "user", Content: t.Question}, policy.Message{Role: "assistant", Content: t.Answer})
		i++
	}
	messages = append(messages, policy.Message{Role: "user", Content: in.Question})
	for _, m := range messages {
		available -= len(m.Content) + 16
	}
	if available < 0 {
		return nil, ErrLength
	}
	return messages, nil
}

func textOK(text string) bool {
	return len(text) <= 64<<10 && utf8.ValidString(text) && strings.TrimSpace(text) != "" && !strings.ContainsRune(text, 0)
}
