package model

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
)

type toolDefinition struct {
	// Type 固定要求函数调用，不向服务申请联网工具。
	Type string `json:"type"`
	// Function 限定模型能提出的名称与参数。
	Function toolFunction `json:"function"`
}

type toolFunction struct {
	// Name 是应用支持的工具名。
	Name string `json:"name"`
	// Description 说明仅可提议本机操作。
	Description string `json:"description"`
	// Parameters 是本版固定的参数定义。实际返回另由会话模块严格核对。
	Parameters map[string]any `json:"parameters"`
}

func dictionaryTools(inline bool) []toolDefinition {
	field := func(values ...string) map[string]any {
		v := map[string]any{"type": "string"}
		if len(values) > 0 {
			v["enum"] = values
		}
		return v
	}
	tool := func(name, desc string, props map[string]any) toolDefinition {
		return toolDefinition{"function", toolFunction{name, desc, map[string]any{"type": "object", "properties": props, "required": []string{"action"}, "additionalProperties": false}}}
	}
	// 已签收的旧版请求仍按原工具清单计算正文摘要。
	update := "只预览。add 带 kind（word 个人词或 phrase 快捷短语）、text 和 code。其余带 target（指代用 current，否则原词）。change_code 或 change_pinyin 另带 code，change_text 另带 text。"
	if inline {
		update = "只提议修改。add 带 kind（word 个人词或 phrase 快捷短语）和 text，只有本句明示编码才带 code。其余带 target（指代用 current，否则原词）。change_code 和 change_pinyin 带 code，change_text 带 text。exclude 排除，restore 恢复，adopt 采用建议。"
	}
	return []toolDefinition{
		tool("dictionary_query", "查询词典。find 带 term 原词、拼音或短码，compare 带 from 和 to 两个版本号（数字字符串），其余只需 action。", map[string]any{
			"action": field("find", "summary", "entries", "conflicts", "candidates", "held", "rejected", "pending", "exports", "compare", "focus"), "term": field(), "from": field(), "to": field()}),
		tool("dictionary_update", update, map[string]any{
			"action": field("add", "change_code", "change_pinyin", "change_text", "exclude", "restore", "adopt"), "target": field(), "kind": field("word", "phrase"), "text": field(), "code": field()}),
	}
}

// 只从唯一原生调用取参数。服务端编号不参与本机引用，普通文本没有进入该通道的机会。
func toolReply(raw jsontext.Value) string {
	var calls []struct {
		// ID 只验证本次调用的协议格式。
		ID string `json:"id"`
		// Type 只接受 function。
		Type string `json:"type"`
		// Function 的原始参数字符串交由业务层按本句核对。
		Function struct {
			// Name 不得指定清单外的操作。
			Name string `json:"name"`
			// Arguments 保留原 JSON，重复键不能被覆盖。
			Arguments string `json:"arguments"`
		} `json:"function"`
	}
	if json.Unmarshal(raw, &calls, json.RejectUnknownMembers(true)) != nil || len(calls) != 1 {
		return ""
	}
	c := calls[0]
	f := c.Function
	if !serviceID.MatchString(c.ID) || c.Type != "function" || f.Name != "dictionary_update" && f.Name != "dictionary_query" || len(f.Arguments) > 4096 || f.Arguments == "" {
		return ""
	}
	b, e := json.Marshal(f)
	if e != nil {
		return ""
	}
	return string(b)
}
