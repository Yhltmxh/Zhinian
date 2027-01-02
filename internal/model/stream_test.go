package model

import (
	"strings"
	"testing"
	"testing/iotest"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 逐字节拆开中文和 CRLF，证明进度来自已核对的事件，不能误发心跳、推理或半个字符。
const streamStart = ": keep-alive\r\n\r\n" +
	`data: {"id":"id01","object":"chat.completion.chunk","created":1,"model":"deepseek-flash",
data: "choices":[{"index":0,"delta":{"role":"assistant","content":"","reasoning_content":"NEVER_KEEP"},"finish_reason":null}],"usage":null}

data: {"id":"id01","object":"chat.completion.chunk","model":"deepseek-flash","choices":[{"index":0,"delta":{"content":"你好"},"finish_reason":null}]}

`

const streamEnd = `data: {"id":"id01","object":"chat.completion.chunk","model":"deepseek-flash","choices":[{"index":0,"delta":{"content":" **Go**🌱"},"finish_reason":null}]}

data: {"id":"id01","object":"chat.completion.chunk","model":"deepseek-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop","logprobs":null}],"usage":{"prompt_tokens":10,"completion_tokens":8,"total_tokens":18}}

data: [DONE]

`

func TestDeepSeekStream(t *testing.T) {
	var seen []string
	r := deepProfile().readStream("text/event-stream; charset=UTF-8", iotest.OneByteReader(strings.NewReader(streamStart+streamEnd)), func(s string) { seen = append(seen, s) })
	if r.Finish != "stop" || r.Content != "你好 **Go**🌱" || r.responseID != hashBytes([]byte("id01")) || usageOf([]byte(r.Usage)).counts() != (reading{10, 8, 18}) || len(seen) != 2 || seen[0] != "你好" || seen[1] != r.Content {
		t.Fatal("未逐段交付正文或完整回执归属错误")
	}
}

func TestDeepSeekStreamUsage(t *testing.T) {
	// 结束事件可以有可信用量但没有合格正文。用量缺失也不能抹去本轮完整回答。
	for _, c := range []struct {
		name, end       string
		complete, known bool
	}{
		{"无用量", strings.Replace(streamEnd, `,"usage":{"prompt_tokens":10,"completion_tokens":8,"total_tokens":18}`, "", 1), true, false},
		{"截断", strings.Replace(streamEnd, "stop", "length", 1), false, true},
		{"工具", strings.Replace(streamEnd, `"delta":{}`, `"delta":{"tool_calls":[{}]}`, 1), false, true},
		{"换标识", strings.ReplaceAll(streamEnd, "id01", "id02"), false, false},
		{"用途外元数据", strings.Replace(streamEnd, `"usage":`, `"other":1,"usage":`, 1), false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := deepProfile().readStream("text/event-stream", strings.NewReader(streamStart+c.end), nil)
			if (r.Content != "") != c.complete || (usageOf([]byte(r.Usage)).counts().Total == 18) != c.known {
				t.Fatal("未分开验证回答与同次用量")
			}
		})
	}
}

func TestDeepSeekStreamBoundaries(t *testing.T) {
	p := deepProfile()
	if r := p.readStream("application/json", strings.NewReader(streamStart+streamEnd), nil); r.Finish == "stop" {
		t.Fatal("未核对流式媒体类型")
	}
	for _, c := range []struct{ name, data, finish string }{
		{"断开", streamStart, "timeout"},
		{"无结束标记", streamStart + strings.Split(streamEnd, "data: [DONE]")[0], "timeout"},
		{"提前结束", streamStart + "data: [DONE]\n\n", "malformed"},
		{"结束后重复", streamStart + streamEnd + "data: [DONE]\n\n", "malformed"},
		{"心跳超限", strings.Repeat(":"+strings.Repeat("x", 4094)+"\n", maxStream/4096) + streamStart + streamEnd, "timeout"},
		{"事件超限", streamStart + "data: " + strings.Repeat(" ", maxCompletion) + "\n\n" + streamEnd, "timeout"},
		{"错模型", streamStart + strings.Replace(streamEnd, "deepseek-flash", "other", 1), "malformed"},
		{"串请求", streamStart + strings.Replace(streamEnd, "id01", "id02", 1), "malformed"},
		{"错角色", strings.Replace(streamStart, "assistant", "tool", 1) + streamEnd, "malformed"},
		{"额外工具", strings.Replace(streamStart, `"你好"`, `"你好","tool_calls":[]`, 1) + streamEnd, "malformed"},
		{"多选", strings.Replace(streamStart, `}]`, `},{}]`, 1) + streamEnd, "malformed"},
		{"零字节", strings.Replace(streamStart, "你好", `\u0000`, 1) + streamEnd, "malformed"},
		{"超长", strings.Replace(streamStart, "你好", strings.Repeat("x", 64<<10), 1) + streamEnd, "malformed"},
		{"截断", streamStart + strings.Replace(streamEnd, "stop", "length", 1), "length"},
		{"拒绝", streamStart + strings.Replace(streamEnd, "stop", "content_filter", 1), "refused"},
		{"额外分片", streamStart + strings.Replace(streamEnd, "data: [DONE]", streamEnd, 1), "malformed"},
		{"重复键", streamStart + strings.Replace(streamEnd, `"index":0`, `"index":0,"index":0`, 1), "malformed"},
		{"服务错误", streamStart + "data: {\"error\":\"secret\"}\n\n", "malformed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := p.readStream("text/event-stream", strings.NewReader(c.data), func(s string) {
				if s != "你好" && s != "你好 **Go**🌱" && s != strings.Repeat("x", 64<<10) {
					t.Fatal("透传非法片段")
				}
			})
			if r.Content != "" || r.Finish != c.finish {
				t.Fatal("不完整的回答必须隔离", r.Finish)
			}
		})
	}
}

func TestStreamRequestScope(t *testing.T) {
	d := open(t, t.TempDir())
	p, words := offlineCase(t, d)
	session := chatCase(t, d, p, "7", words.Recipient)
	q := trialChat(t, d, p, session, policy.Ask, "合成问题", nil)
	q.Recipient = Recipient{Revision: 1, Profile: deepProfile(), KeyVersion: id("a"), Mode: "live"}
	q.loopback = false
	base, _, err := q.freeze()
	if err != nil {
		t.Fatal(err)
	}
	q.Stream = true
	plan, body, err := q.freeze()
	if err != nil || plan.Digest() == base.Digest() || !strings.Contains(body, `"stream":true,"thinking":{"type":"disabled"}`) {
		t.Fatal("预览未绑定流式协议", err)
	}
	words.Recipient, words.Stream = q.Recipient, true
	intent := trialChat(t, d, p, session, policy.Understand, "合成意图", nil)
	intent.Recipient, intent.Stream = q.Recipient, true
	custom, isolated := q, q
	custom.Recipient.Profile = customProfile(t)
	isolated.Recipient.Mode, isolated.Recipient.Target = "isolated", id("b")
	for _, other := range []Request{words, intent, custom, isolated} {
		if _, _, err := other.freeze(); err == nil {
			t.Fatal("越过流式范围")
		}
	}
}
