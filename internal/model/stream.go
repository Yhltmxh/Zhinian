package model

import (
	"bufio"
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"mime"
	"strings"
)

// 分片重复携带服务元数据。分别限制整条连接、单事件和最终正文，心跳也计入总量。
const maxStream = 16 << 20

type streamChoice struct {
	// Index 只允许一个候选且序号为零。
	Index *int `json:"index"`
	// Finish 非空时结束正文，仍要核对结束标记。
	Finish string `json:"finish_reason"`
	// Logprobs 仅接受空值或对象，不展示。
	Logprobs jsontext.Value `json:"logprobs"`
	// Delta 在确认结束标识和用量后再核对，未知扩展不能作为正文。
	Delta jsontext.Value `json:"delta"`
	// Unknown 出现任何扩展即拒绝交付。
	Unknown jsontext.Value `json:",embed"`
}

type streamDelta struct {
	// Role 只允许服务声明助手身份。
	Role string `json:"role"`
	// Content 是本次新增的正文。
	Content string `json:"content"`
	// Reasoning 只识别并丢弃，不能进入进度或回执。
	Reasoning *string `json:"reasoning_content"`
}

type streamAnswer struct {
	id, finish string
	text       strings.Builder
	reply      Reply
}

// 只识别 DeepSeek 的 data 事件和心跳注释。按空行分派，网络分包不影响字符和事件边界。
// 读到一半断开不能当作正常停止，也不能返回已经展示过的临时正文。
func (p Profile) readStream(media string, src io.Reader, progress func(string)) Reply {
	s := streamAnswer{reply: Reply{Finish: "malformed"}}
	typ, params, err := mime.ParseMediaType(media)
	if !p.DeepSeek() || err != nil || typ != "text/event-stream" || params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8") {
		return s.reply
	}
	body := &io.LimitedReader{R: src, N: maxStream + 1}
	lines := bufio.NewScanner(body)
	lines.Buffer(nil, maxCompletion)
	var event []byte
	done := false
	for lines.Scan() {
		line := lines.Bytes()
		if len(line) > 0 {
			if line[0] == ':' {
				continue
			}
			part, ok := bytes.CutPrefix(line, []byte("data:"))
			if !ok || done || len(event)+len(part)+1 > maxCompletion {
				return s.reply
			}
			event = append(event, bytes.TrimPrefix(part, []byte(" "))...)
			event = append(event, '\n')
			continue
		}
		if len(event) == 0 {
			continue
		}
		if bytes.Equal(event, []byte("[DONE]\n")) {
			if s.finish == "" {
				return s.reply
			}
			done = true
		} else if s.finish != "" || !s.append(p.Name, event, progress) {
			return s.reply
		}
		event = event[:0]
	}
	switch {
	case lines.Err() != nil || body.N == 0 || !done:
		s.reply.Finish = "timeout"
	case s.finish == "length":
		s.reply.Finish = "length"
	case s.finish == "content_filter":
		s.reply.Finish = "refused"
	case s.finish == "stop" && strings.TrimSpace(s.text.String()) != "":
		s.reply.Finish, s.reply.Content = "stop", s.text.String()
	}
	return s.reply
}

// 同一条流必须始终对应同一回答。只采用结束分片的整轮用量，缺失时按未知处理。
func (s *streamAnswer) append(model string, data []byte, progress func(string)) bool {
	var v completionEnvelope
	var id, object string
	if json.Unmarshal(data, &v) != nil || v.Model != model || json.Unmarshal(v.Object, &object) != nil || object != "chat.completion.chunk" ||
		json.Unmarshal(v.ID, &id) != nil || !serviceID.MatchString(id) || s.id != "" && id != s.id {
		return false
	}
	if s.id == "" {
		s.id = id
		s.reply.responseID = hashBytes([]byte(id))
	}
	var choices []streamChoice
	if json.Unmarshal(v.Choices, &choices) != nil || len(choices) != 1 {
		return false
	}
	c := choices[0]
	if c.Index == nil || *c.Index != 0 {
		return false
	}
	if c.Finish != "" {
		s.finish = c.Finish
		if len(v.Usage) <= 8192 {
			s.reply.Usage = string(v.Usage)
		}
	} else if k := v.Usage.Kind(); k != 0 && k != 'n' {
		return false
	}
	if !v.validMetadata(false) || len(c.Unknown) != 0 {
		return false
	}
	if k := c.Logprobs.Kind(); k != 0 && k != 'n' && k != '{' {
		return false
	}
	var delta streamDelta
	if c.Delta.Kind() != '{' || json.Unmarshal(c.Delta, &delta, json.RejectUnknownMembers(true)) != nil || delta.Role != "" && delta.Role != "assistant" {
		return false
	}
	if c.Finish != "" && c.Finish != "stop" {
		return true
	}
	part := delta.Content
	if s.text.Len()+len(part) > 64<<10 || strings.ContainsRune(part, 0) {
		return false
	}
	if part != "" {
		s.text.WriteString(part)
		if progress != nil {
			progress(s.text.String())
		}
	}
	return true
}
