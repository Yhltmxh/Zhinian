package model

import (
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/distill"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

const deepResponse = `{"id":"trial-resp_01","object":"chat.completion","created":1830000000,"model":"deepseek-flash","system_fingerprint":"fp-local","choices":[{"index":0,"finish_reason":"stop","logprobs":null,"message":{"role":"assistant","content":"只交付此答","reasoning_content":"NEVER_KEEP_THOUGHTS"}}],"usage":{"prompt_tokens":120,"prompt_cache_hit_tokens":40,"prompt_cache_miss_tokens":80,"completion_tokens":30,"completion_tokens_details":{"reasoning_tokens":8,"safety_tokens":2},"total_tokens":150,"billing":"DO_NOT_KEEP"}}`

func TestDeepSeekRequestOptions(t *testing.T) {
	d := open(t, t.TempDir())
	p, words := offlineCase(t, d)
	r := Recipient{Revision: 1, Profile: deepProfile(), KeyVersion: id("a"), Mode: "isolated", Target: id("b")}
	session := chatCase(t, d, p, "7", words.Recipient)
	ask := trialChat(t, d, p, session, policy.Ask, "合成问题", nil)
	intent := trialChat(t, d, p, session, policy.Understand, "合成意图", nil)
	obj, err := chat.UnderstandObject(*sessionBase(session), chat.Input{Question: "合成意图"}, 8192)
	if err != nil {
		t.Fatal(err)
	}
	intent.Dialogue = &obj
	words.Template = distill.WordObjectTemplate()
	for i, q := range []Request{ask, intent, words} {
		q.Recipient = r
		q.loopback = false
		plan, body, err := q.freeze()
		if err != nil {
			t.Fatal("未能按用途形成请求", i, err)
		}
		tail := `,"max_tokens":2048,"stream":false,"thinking":{"type":"disabled"}`
		if i > 0 {
			tail += `,"response_format":{"type":"json_object"}`
		}
		if !strings.HasSuffix(body, tail+"}") || !strings.HasPrefix(body, `{"model":"deepseek-flash","messages":[{"role":"system",`) || strings.Contains(body, "tools") || strings.Count(body, `"role"`) != 2 {
			t.Fatal("正文选项或角色错误", i)
		}
		if i > 0 && (!strings.Contains(body, "JSON") || !strings.Contains(body, "示例") || strings.Contains(body, "pgdb") || strings.Contains(body, "知年评估")) {
			t.Fatal("模板须带独立的 JSON 示例", i)
		}
		other := q
		other.Recipient.Target = id("c")
		changed, _, err := other.freeze()
		if err != nil || changed.Digest() == plan.Digest() {
			t.Fatal("接收端身份未绑定", i)
		}
		other.Recipient.Mode = "local"
		other.Recipient.Target = ""
		local, _, err := other.freeze()
		if err != nil || local.Digest() == plan.Digest() {
			t.Fatal("普通预览与隔离批准混淆")
		}
		other.Recipient.Profile.Endpoint = isolatedURL
		if _, _, err = other.freeze(); err == nil {
			t.Fatal("替换端点后仍能核准")
		}
		if i == 1 {
			q.Dialogue.Template = "intent-v1"
			if _, _, err = q.freeze(); err == nil {
				t.Fatal("接受旧模板")
			}
		}
	}
}
func sessionBase(q Request) *policy.Dialogue {
	x := *q.Dialogue
	x.Template = ""
	x.Messages = nil
	return &x
}

func TestDeepSeekOnlyCompleteText(t *testing.T) {
	parse := func(raw string) Reply { return completionReply(200, "application/json", []byte(raw), "deepseek-flash") }
	r := parse("\r\n\n" + deepResponse)
	if r.Finish != "stop" || r.Content != "只交付此答" || usageOf([]byte(r.Usage)).counts() != (reading{120, 30, 150}) {
		t.Fatal("合法元数据和排队空行不应丢失完整回答或重复累计明细")
	}
	for _, c := range []struct {
		before, after string
		keep          bool
	}{
		{"trial-resp_01", strings.Repeat("x", 129), false},
		{"trial-resp_01", "id with spaces", false},
		{"deepseek-flash", "deepseek-v4-pro", false},
		{"chat.completion", "chat.completion.chunk", false},
		{"只交付此答", "  ", true},
		{"只交付此答", "\\u0000", true},
		{"stop", "aborted", true}, {"stop", "length", true}, {"stop", "content_filter", true}, {"stop", "insufficient_system_resource", true},
		{`"logprobs":null`, `"logprobs":123`, true},
		{`"fp-local"`, "7", true}, {`"fp-local"`, "{}", true},
		{`"message":`, `"tool_calls":[],"message":`, true},
		{`"role":"assistant"`, `"role":"assistant","refusal":"拒绝"`, true},
		{`"role":"assistant"`, `"role":"assistant","tool_calls":[]`, true},
		{`"role":"assistant"`, `"role":"assistant","function_call":{}`, true},
		{`}],"usage"`, `},{}],"usage"`, true},
		{`"role":"assistant"`, `"role":"tool"`, true},
	} {
		x := parse(strings.Replace(deepResponse, c.before, c.after, 1))
		if x.Content != "" || x.Finish == "stop" || (usageOf([]byte(x.Usage)).counts().Total == 150) != c.keep {
			t.Errorf("错误回答或用量归属错误，样本 %s", c.before)
		}
	}
	for status, want := range map[int]string{401: "refused", 402: "refused", 429: "limit", 307: "timeout", 500: "timeout"} {
		if x := completionReply(status, "application/json", []byte(`{"error":{"message":"NEVER_EXPOSE"}}`), "deepseek-flash"); x.Finish != want || x.Content != "" || x.Usage != "" {
			t.Error("平台错误没有转为本机结果", status)
		}
	}
}
