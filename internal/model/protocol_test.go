package model

import (
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

const isolatedURL = "https://127.0.0.1:23791/v1/chat/completions"

func TestIsolatedRequestFreezesActualBytes(t *testing.T) {
	d := open(t, t.TempDir())
	p, note := offlineCase(t, d)
	note.Recipient.Profile.Endpoint = isolatedURL
	chat := chatCase(t, d, p, "7", note.Recipient)
	for _, q := range []Request{note, chat} {
		ordinary, original, e := q.freeze()
		if e != nil {
			t.Fatal(e)
		}
		q.loopback = true
		plan, body, e := q.freeze()
		if e != nil || plan.Digest() == ordinary.Digest() {
			t.Fatal("隔离接收端不可沿用固定回答的批准", e)
		}
		want := `{"model":"sample-1","messages":[{"role":"system","content":"指令"},{"role":"user","content":"我的问题"}],"max_tokens":512,"stream":false}`
		if q.Dialogue == nil {
			want = `{"model":"sample-1","messages":[{"role":"system","content":"只看两个字段"},{"role":"user","content":"[{\"ref\":\"s1\",\"field\":\"title\",\"text\":\"重庆银行接口联调\"},{\"ref\":\"s2\",\"field\":\"tag\",\"text\":\"PostgreSQL\"}]"}],"max_tokens":512,"stream":false}`
			if !strings.HasPrefix(original, `{"template":`) {
				t.Fatal("旧版离线请求字节发生变化")
			}
		} else if body != original {
			t.Fatal("同一组问答的消息序列不一致")
		}
		if body != want || plan.Digest() != ordinary.Loopback(hashBytes([]byte(want))).Digest() || plan.Digest() == ordinary.Loopback(hashBytes([]byte(want+" "))).Digest() {
			t.Fatal("批准未核对完整的非流式请求字节")
		}
		for _, url := range []string{"https://api.example.invalid/v1/chat/completions", "https://localhost/v1/chat/completions", "https://127.0.0.1/foo", "https://127.0.0.1:443/v1/chat/completions?token=DEMO", "http://127.0.0.1:8080/v1/chat/completions"} {
			q.Recipient.Profile.Endpoint = url
			if _, _, e := q.freeze(); e == nil {
				t.Fatal("隔离模式接受非指定回环端点")
			}
		}
	}
	if (policy.ModelPlan{}).Loopback(id("e")).Digest() != "" {
		t.Fatal("不能凭空生成批准范围")
	}
}

const plainResponse = `{"id":"synthetic-id","model":"sample-1","object":"chat.completion","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"收到"}}],"usage":{"prompt_tokens":120,"completion_tokens":30,"cost":9}}`

func TestCompletionResponseOnlyOneTextAnswer(t *testing.T) {
	const msg = `"role":"assistant","content":"收到"`
	parse := func(body string) Reply {
		return completionReply(200, "application/json; charset=UTF-8", []byte(body), "sample-1")
	}
	good := parse(plainResponse)
	if good.Finish != "stop" || good.Content != "收到" || usageOf([]byte(good.Usage)).counts().Total != 150 {
		t.Fatal("完整回答或用量缺失")
	}
	for _, c := range []struct{ old, new, finish string }{
		{msg, `"role":"user","content":"收到"`, "malformed"},
		{msg, msg + `,"tool_calls":[{"function":{"name":"write"}}]`, "malformed"},
		{msg, msg + `,"function_call":{}`, "malformed"},
		{msg, msg + `,"refusal":"不支持"`, "refused"},
		{msg, `"role":"assistant","content":null,"refusal":"拒绝"`, "refused"},
		{msg, `"role":"assistant","content":[{"text":"文本"}]`, "malformed"},
		{msg, msg + `,"content":"第二个答案"`, "malformed"},
		{msg, `"role":"assistant","content":" "`, "malformed"},
		{"收到", strings.Repeat("a", 65537), "malformed"},
		{"stop", "tool_calls", "malformed"},
		{"stop", "content_filter", "refused"},
		{"stop", "length", "length"},
		{"sample-1", "different", "malformed"},
		{`"index":0,`, ``, "malformed"},
		{`"index":0`, `"index":1`, "malformed"},
		{`}],"usage"`, `},{}],"usage"`, "malformed"},
		{`"choices"`, `"tools":[],"choices"`, "malformed"},
		{`"object":"chat.completion"`, `"object":"chat.completion.chunk"`, "malformed"},
	} {
		got := parse(strings.Replace(plainResponse, c.old, c.new, 1))
		if got.Finish != c.finish || got.Content != "" {
			t.Fatalf("非文本或未完成回答被接受，预期 %s，实际 %s", c.finish, got.Finish)
		}
	}
	for _, b := range []string{"", plainResponse + "{}", plainResponse[:len(plainResponse)-1], string([]byte{0xff}), strings.Repeat(" ", maxCompletion+1)} {
		if parse(b).Finish != "malformed" {
			t.Fatal("无效正文未拒绝")
		}
	}
	for status, expected := range map[int]string{301: "timeout", 307: "timeout", 400: "refused", 401: "refused", 403: "refused", 408: "timeout", 429: "limit", 500: "timeout", 503: "timeout"} {
		x := completionReply(status, "application/json", []byte(plainResponse), "sample-1")
		if x.Finish != expected || x.Content != "" {
			t.Fatal("错误状态返回了回答或允许重发", status)
		}
	}
	for _, mime := range []string{"text/event-stream", "text/html", "application/json;charset=gbk", ""} {
		if completionReply(200, mime, []byte(plainResponse), "sample-1").Finish != "malformed" {
			t.Fatal("接收非 UTF-8 文本协议")
		}
	}
}

func TestCompletionResponseKeepsAttributableUsage(t *testing.T) {
	for _, c := range []struct {
		from, to string
		keep     bool
	}{
		{`"choices"`, `"tools":[],"choices"`, true},
		{`"choices"`, `"created":"wrong","choices"`, true},
		{`"choices"`, `"choices":null,"choices"`, false},
		{`"model"`, `"model":"sample-1","model"`, false},
		{`"usage"`, `"usage":{},"usage"`, false},
		{`"synthetic-id"`, `" "`, false},
		{`"sample-1"`, `"other"`, false},
		{`"chat.completion"`, `"chat.completion.chunk"`, false},
		{`9}}`, `9}`, false},
	} {
		body := strings.Replace(plainResponse, c.from, c.to, 1)
		out := completionReply(200, "application/json", []byte(body), "sample-1")
		if out.Finish != "malformed" || out.Content != "" || (usageOf([]byte(out.Usage)).counts().Total == 150) != c.keep || !c.keep && out.Usage != "" {
			t.Errorf("回答拒绝与用量归属未独立核实，预期保留用量 %t", c.keep)
		}
	}
}

func TestCompletionFailedStatusReceipt(t *testing.T) {
	for code, expected := range map[int]string{401: "refused", 429: "limit", 500: "timeout", 503: "timeout"} {
		r := completionReply(code, "application/json", []byte(plainResponse), "sample-1")
		if r.Content != "" || r.Finish != expected || r.responseID != hashBytes([]byte("synthetic-id")) || usageOf([]byte(r.Usage)).counts().Total != 150 {
			t.Error("失败状态的送达、用量和标识未独立处理", code)
		}
		for _, bad := range []string{strings.Replace(plainResponse, "sample-1", "other", 1), strings.Replace(plainResponse, "synthetic-id", "bad id", 1), strings.Replace(plainResponse, "chat.completion", "other", 1)} {
			r = completionReply(code, "application/json", []byte(bad), "sample-1")
			if r.responseID != "" || r.Usage != "" || r.Content != "" || r.Finish != expected {
				t.Error("保留无法归属的服务回执", code)
			}
		}
	}
}

func TestFailureReceiptOptionalIdentity(t *testing.T) {
	for _, tc := range []struct {
		member string
		keep   bool
	}{
		{"", true}, {`"id":"ok","object":"chat.completion",`, true},
		{`"id":"",`, false}, {`"id":null,`, false},
		{`"object":"",`, false}, {`"object":null,`, false},
	} {
		raw := []byte(`{` + tc.member + `"model":"sample-1","usage":{"total_tokens":0}}`)
		v := completionReply(429, "application/json", raw, "sample-1")
		if v.Finish != "limit" || v.Content != "" || (usageOf([]byte(v.Usage)).counts().Total == 0) != tc.keep {
			t.Error("错误身份与省略字段混淆", tc.member)
		}
	}
}

// 固定协议的旧用例只给出模型名，不能借用自定义服务允许的元数据。
func completionReply(status int, media string, raw []byte, model string) Reply {
	return Profile{Name: model}.readReply(status, media, raw)
}
