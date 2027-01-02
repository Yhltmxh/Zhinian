package model

import (
	"strings"
	"testing"
)

func TestDictionaryToolReplies(t *testing.T) {
	p := deepProfile()
	call := `{"type":"function","id":"c1","function":{"name":"dictionary_query","arguments":"{\"action\":\"summary\"}"}}`
	raw := `{"id":"r1","object":"chat.completion","model":"deepseek-flash","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"tool_calls":[` + call + `]}}]}`
	read := func(s string) Reply { return p.readCompletion(200, "application/json", []byte(s), true) }
	if r := read(raw); r.Finish != "stop" || !strings.Contains(r.Content, "dictionary_query") {
		t.Fatal("未识别工具")
	}
	if p.readReply(200, "application/json", []byte(raw)).Finish == "stop" {
		t.Fatal("普通用途接收了工具")
	}
	for _, pair := range [][2]string{
		{call, call + "," + call}, {call, ""}, {"dictionary_query", "dictionary_export"}, {`"id":"c1"`, `"id":"c1","approve":true`},
		{`"content":null`, `"content":"已经保存"`}, {`"finish_reason":"tool_calls"`, `"finish_reason":"stop"`}, {`"finish_reason":"tool_calls"`, `"finish_reason":"length"`}, {`"type":"function"`, `"type":"server"`},
	} {
		if r := read(strings.Replace(raw, pair[0], pair[1], 1)); r.Finish == "stop" || r.Content != "" {
			t.Fatal("越界工具被接受", pair[0])
		}
	}
}

func TestDictionaryToolMayDecline(t *testing.T) {
	p := deepProfile()
	// 文本里即便有完整函数与参数，也只能交付为解释，不得拿它当原生函数回执。
	raw := `{"id":"r1","object":"chat.completion","model":"deepseek-flash","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"{\"name\":\"dictionary_update\",\"arguments\":\"{}\"}"}}]}`
	r := p.readCompletion(200, "application/json", []byte(raw), true)
	if r.Finish != "stop" || r.Content != `{"text":"{\"name\":\"dictionary_update\",\"arguments\":\"{}\"}"}` {
		t.Fatal("模型未调用工具时的说明没有单独标记")
	}
	for _, extra := range []string{`"tool_calls":[{}],`, `"function_call":{"name":"x"},`} {
		if p.readCompletion(200, "application/json", []byte(strings.Replace(raw, `"role"`, extra+`"role"`, 1)), true).Finish == "stop" {
			t.Fatal("混杂结构化动作时仍接受文本")
		}
	}
}
