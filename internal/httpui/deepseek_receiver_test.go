package httpui

import (
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/model"
)

// 工作台样本独立于模板中的示例。一次后台只应接管这一条，不靠读取原任务拼出期望值。
type localAnswer struct {
	number, input, output int
	system                string
	turns                 []string
	answer                string
}

const (
	walk          = "本次活动 A 是步行，B 是骑车。请只回复收到"
	askB          = "刚才的 B 是什么？"
	receivedWalk  = "收到"
	ride          = "B 是骑车，A 是步行。"
	codeRequest   = "麻烦把刚查到的那条短码换成 pgdb"
	otherCode     = "刚那条的简码我想换一个，就用 pgdb 吧"
	codeAnswer    = `{"action":"code","value":"pgdb"}`
	noteSelection = `[{"ref":"s1","field":"title","text":"重庆银行接口联调"},{"ref":"s2","field":"tag","text":"PostgreSQL"}]`
	noteAnswer    = `{"candidates":[{"ref":"s1","kind":"word","text":"重庆银行","code":"zhong qing yin xing"},{"ref":"s2","kind":"phrase","text":"PostgreSQL","code":"znpg"}]}`
	goQuestion    = "合成路线里，甲是轮船，乙是缆车。"
	goReply       = "已记下这两种交通方式。"
	goNext        = "乙是怎么走的？"
	goLast        = "乙乘缆车。"
	// 测试接收端独立固定各用途指令的字节指纹。生产模板变更须重新核对。
	toolsSystem  = "abe8252baca3f6498cbc6be13ba4b69f3a8b5aad9d826bad77b7a6d62d44d18e"
	askSystem    = "f4e2fd0508a5e008918b7663f31e5ac4a190147ac99e6802e1256cb0bc0d25fe"
	intentSystem = "1cc8b490dd7d44ec8a919b9b53e762fac63e52bd5d80faf880a086af161337a1"
	wordsSystem  = "6aa09861bcb30fdf89c0320490783bbe08c041d41055a00abf5a28f13207c960"
)

func sampleResponse(name string) localAnswer {
	switch name {
	case "first":
		return localAnswer{1, 101, 11, askSystem, []string{walk}, receivedWalk}
	case "second":
		return localAnswer{2, 123, 19, askSystem, []string{walk, receivedWalk, askB}, ride}
	case "intent", "candidate", "first-candidate":
		return localAnswer{3, 143, 23, intentSystem, []string{codeRequest}, codeAnswer}
	case "words", "decline", "visibility":
		return localAnswer{4, 173, 47, wordsSystem, []string{noteSelection}, noteAnswer}
	case "start-go", "close", "cancel", "lost", "http":
		return localAnswer{5, 89, 10, askSystem, []string{goQuestion}, goReply}
	case "continue":
		return localAnswer{6, 110, 17, askSystem, []string{goQuestion, goReply, goNext}, goLast}
	case "other":
		return localAnswer{7, 130, 25, intentSystem, []string{otherCode}, codeAnswer}
	case "clarify":
		return localAnswer{11, 143, 9, intentSystem, []string{codeRequest}, `{"action":"clarify"}`}
	case "empty":
		return localAnswer{8, 155, 12, wordsSystem, []string{noteSelection}, `{"candidates":[]}`}
	}
	return localAnswer{}
}

// 同一工作台先连续追问，再只发本句、另开新会话。重启后按第一段会话核对全部上文。
func dailyAnswers() []localAnswer {
	return []localAnswer{sampleResponse("first"), sampleResponse("second"), sampleResponse("http"),
		{9, 65, 10, askSystem, []string{"新话题，问候一下"}, "你好。"},
		{10, 132, 24, askSystem, []string{walk, receivedWalk, askB, ride, goQuestion, goReply, goNext}, goLast},
	}
}

// 同一会话交替接收流式问答和非流式工具请求。最后一次正文只允许带入首轮问答。
func inlineAnswers() []localAnswer {
	const ask, reply = "Go 的 goroutine 是什么？", "它是 Go 的轻量级并发执行单元。"
	return []localAnswer{
		{14, 74, 13, askSystem, []string{ask}, reply},
		{15, 103, 18, toolsSystem, []string{"顺便把 goroutine 加到我的词典里"}, `{"action":"add","kind":"phrase","text":"goroutine"}`},
		{16, 105, 14, toolsSystem, []string{"查短码 gor"}, `{"action":"find","term":"gor"}`},
		{17, 110, 12, toolsSystem, []string{"太长了，以后敲 gr 就出这句吧"}, `{"action":"change_code","target":"current","code":"gr"}`},
		{18, 107, 16, toolsSystem, []string{"排除它"}, `{"action":"exclude","target":"current"}`},
		{19, 110, 18, toolsSystem, []string{"帮我整理一下个人词典"}, "想查哪个**词条**？"},
		{20, 99, 12, askSystem, []string{ask, reply, "接着讲讲 Go 的 channel。"}, "channel 用于传递数据。"},
	}
}

type receiver struct {
	// sequence 仅给同一进程的多轮样本，按实收顺序逐条比对。
	sequence []localAnswer
	localAnswer
	arrived, valid atomic.Int64
	wire           interface{ Handoffs() int64 }
	service        bool
	// custom 在测试启动前由合成样本指定，不采信来自工作台的接收方信息。
	custom  bool
	stream  bool
	release chan struct{}
}

// 先计实收，再逐字比较完整请求。既不向日志输出请求、认证头，也不把它们带进回答。
func (f *receiver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n := f.arrived.Add(1)
	expected := f.localAnswer
	if n <= int64(len(f.sequence)) {
		expected = f.sequence[n-1]
	} else if n != 1 {
		w.WriteHeader(400)
		return
	}
	host, authority, path := "api.deepseek.com", "api.deepseek.com", "/chat/completions"
	if f.custom {
		host, authority, path = "api.synth.test", "api.synth.test:8443", "/v1/chat/completions"
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 256<<10+1))
	if err != nil || expected.number == 0 || r.Method != "POST" || r.TLS == nil || r.RequestURI != path || r.Header.Get("Content-Type") != "application/json" || len(r.Header.Values("Authorization")) != 1 || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ZHINIAN-OFFLINE-") {
		w.WriteHeader(400)
		return
	}
	if f.service && (r.Host != authority || r.TLS.ServerName != host || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ZHINIAN-OFFLINE-3C.")) {
		w.WriteHeader(400)
		return
	}
	// Windows 原生路径还要验证长合成凭据跨进程保护后没有被截短。Linux 使用独立的随机替身。
	if runtime.GOOS == "windows" && f.service && f.custom && expected.system == askSystem && r.Header.Get("Authorization") != "Bearer ZHINIAN-OFFLINE-3C.synthetic-form-only"+strings.Repeat("x", 200) {
		w.WriteHeader(400)
		return
	}
	stream := f.stream && expected.system == askSystem
	name, ok := expected.match(body, f.service, f.custom, stream)
	if !ok {
		w.WriteHeader(400)
		return
	}
	f.valid.Add(1)
	w.Header().Set("X-Request-ID", fmt.Sprintf("trial-request-%d", expected.number))
	if stream {
		f.writeStream(w, r, expected, name)
		return
	}
	if f.release != nil {
		select {
		case <-f.release:
		case <-r.Context().Done():
			return
		case <-time.After(30 * time.Second):
			w.WriteHeader(408)
			return
		}
	}
	if expected.system == toolsSystem && expected.number != 19 {
		w.Header().Set("Content-Type", "application/json")
		fn := "dictionary_update"
		if expected.number == 16 {
			fn = "dictionary_query"
		}
		_, _ = fmt.Fprintf(w, `{"id":"trial-%d","object":"chat.completion","model":"deepseek-flash","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":%q,"arguments":%q}}]}}],"usage":{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d}}`, expected.number, fn, expected.answer, expected.input, expected.output, expected.input+expected.output)
		return
	}
	content, _ := json.Marshal(expected.answer)
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, "\n\n"+`{"id":"trial-%d","object":"chat.completion","model":"%s","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":%s,"reasoning_content":"NEVER_KEEP_TRACE"}}],"usage":{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d}}`, expected.number, name, content, expected.input, expected.output, expected.input+expected.output)
}

// 首问按浏览器看到的两段正文分别放行，最后才发用量。停止样本则始终停在半截代码块。
func (f *receiver) writeStream(w http.ResponseWriter, r *http.Request, sample localAnswer, name string) {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	_, _ = io.WriteString(w, ": keep-alive\n\n")
	parts := []string{sample.answer}
	if sample.number == 1 {
		parts = []string{"收", "到"}
	} else if f.release != nil && len(f.sequence) == 0 {
		parts = []string{
			"**已记下**\n\n```go\nfunc main() {\n" + strings.Repeat("    // 合成样本\n", 52),
			"    // 继续追加\n",
		}
	}
	for _, part := range parts {
		raw, _ := json.Marshal(part)
		_, _ = fmt.Fprintf(w, `data: {"id":"trial-%d","object":"chat.completion.chunk","model":"%s","choices":[{"index":0,"delta":{"content":%s,"reasoning_content":"NEVER_KEEP_TRACE"},"finish_reason":null}]}

`, sample.number, name, raw)
		w.(http.Flusher).Flush()
		if f.release != nil && (sample.number == 1 || len(f.sequence) == 0) {
			select {
			case <-f.release:
			case <-r.Context().Done():
				return
			case <-time.After(30 * time.Second):
				return
			}
		}
	}
	_, _ = fmt.Fprintf(w, `data: {"id":"trial-%d","object":"chat.completion.chunk","model":"%s","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d}}

data: [DONE]

`, sample.number, name, sample.input, sample.output, sample.input+sample.output)
}

func (f localAnswer) match(raw []byte, service, custom, stream bool) (string, bool) {
	var body struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(raw, &body) != nil || len(body.Messages) != len(f.turns)+1 {
		return "", false
	}
	instruction := body.Messages[0].Content
	if fmt.Sprintf("%x", sha256.Sum256([]byte(instruction))) != f.system {
		return "", false
	}
	if f.system == toolsSystem {
		var packet struct {
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		text := string(raw)
		ok := service && !custom && !stream && json.Unmarshal(raw, &packet) == nil && len(packet.Tools) == 2 &&
			packet.Tools[0].Function.Name == "dictionary_query" && packet.Tools[1].Function.Name == "dictionary_update" &&
			body.Messages[1].Content == f.turns[0] && !strings.Contains(text, "轻量级并发") &&
			(f.number == 15 || !strings.Contains(text, "goroutine")) && !strings.Contains(text, "subject") &&
			!strings.Contains(text, "response_format") && !strings.Contains(text, `"stream":true`)
		return "deepseek-flash", ok
	}
	name := "deepseek-flash"
	if custom {
		name = "sample/chat:1"
	}
	if f.system != askSystem && !service {
		name = "deepseek-v4-pro"
	}
	quote := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	expected := `{"model":"` + name + `","messages":[{"role":"system","content":` + quote(instruction) + `}`
	for i, s := range f.turns {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		expected += `,{"role":"` + role + `","content":` + quote(s) + `}`
	}
	expected += fmt.Sprintf(`],"max_tokens":2048,"stream":%t`, stream)
	if !custom {
		expected += `,"thinking":{"type":"disabled"}`
	}
	if f.system != askSystem {
		expected += `,"response_format":{"type":"json_object"}`
	}
	return name, string(raw) == expected+"}"
}

func newReceiver(t *testing.T, d *local.Data, sample string) (*app.App, *receiver) {
	t.Helper()
	sample, service := strings.CutPrefix(sample, "service-")
	sample, custom := strings.CutPrefix(sample, "custom-")
	f := &receiver{localAnswer: sampleResponse(sample), service: service, custom: custom}
	if sample == "maintenance" {
		f.sequence = inlineAnswers()
	}
	if sample == "daily" {
		f.sequence = dailyAnswers()[:4]
	}
	if sample == "resume" {
		f.sequence = dailyAnswers()[4:]
	}
	if sample == "close" || sample == "cancel" {
		f.release = make(chan struct{}, 1)
	}
	// 正式路径分别核对预设和合成自定义 URL，使用独立证书池，测试二进制只能拨本机回环。
	if service {
		wire, stop, err := model.NewServiceTrial(f)
		if err != nil {
			t.Fatal("无法启动本机接收端")
		}
		t.Cleanup(stop)
		f.wire = wire
		return app.NewDeepSeek(d, wire), f
	}
	localTLS := httptest.NewTLSServer(f)
	t.Cleanup(localTLS.Close)
	wire, err := model.NewTrial(localTLS)
	if err != nil {
		t.Fatal("仅允许测试进程使用本机接收端")
	}
	f.wire = wire
	a, err := app.NewIsolated(d, wire)
	if err != nil {
		t.Fatal(err)
	}
	return a, f
}

func (f *receiver) check(t *testing.T, n int64) {
	t.Helper()
	if f.wire.Handoffs() != n || f.arrived.Load() != n || f.valid.Load() != n {
		t.Fatalf("期望接管、实收与匹配各 %d 次，实际 %d %d %d", n, f.wire.Handoffs(), f.arrived.Load(), f.valid.Load())
	}
}
