package chat

import (
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 对象只能由本机核实。正反示例不能用验收用词或带出旧短码，容量不足也不能截掉反例。
func TestIntentObjectTemplateSeparatesLocalTarget(t *testing.T) {
	in := Input{Question: "麻烦把刚查到的那条短码换成 pgdb"}
	d, err := UnderstandObject(policy.Dialogue{}, in, 4096)
	if err != nil || d.Template != "intent-v3" || d.Step != policy.Understand || len(d.History) != 0 || len(d.Messages) != 2 || d.Messages[0].Role != "system" || d.Messages[1] != (policy.Message{Role: "user", Content: in.Question}) {
		t.Fatal("改码预览必须使用新版指令和完整原句", err)
	}
	system := d.Messages[0].Content
	for _, want := range []string{"本机", "不能仅因指代返回 clarify", "唯一", "逐字", "示例", "请把它的简码设为 hylw", `{"action":"code","value":"hylw"}`, "不要", `{"action":"clarify"}`} {
		if !strings.Contains(system, want) {
			t.Error("缺少对象边界、取值规则或正反示例", want)
		}
	}
	for _, forbidden := range []string{"pgdb", "znpg", "知年评估", "麻烦把刚查到的那条"} {
		if strings.Contains(system, forbidden) {
			t.Error("模板混入验收样本")
		}
	}
	if _, err := UnderstandObject(policy.Dialogue{}, in, len(system)+len(in.Question)+31); err != ErrLength {
		t.Error("新版示例未计入容量", err)
	}
	if _, err := UnderstandObject(policy.Dialogue{Template: "intent-v4"}, in, 4096); err != ErrInput {
		t.Error("不能把其他版本默认为当前模板", err)
	}
	in.History = []string{strings.Repeat("a", 64)}
	if _, err := UnderstandObject(policy.Dialogue{}, in, 4096); err != ErrInput {
		t.Error("意图理解夹带会话历史", err)
	}
}

func TestIntentOnlyOneExplicitSentence(t *testing.T) {
	text := "刚那条的简码我想换一个，就用 pgdb 吧"
	d, err := Understand(policy.Dialogue{}, Input{Question: text}, 4096)
	if err != nil || d.Step != policy.Understand || d.Template == "" || len(d.History) != 0 || len(d.Messages) != 2 || d.Messages[0].Role != "system" || d.Messages[1] != (policy.Message{Role: "user", Content: text}) {
		t.Fatal("不得附带历史、词典或目标", err)
	}
	if _, err := Understand(policy.Dialogue{}, Input{Question: text, History: []string{strings.Repeat("a", 64)}}, 4096); err == nil {
		t.Fatal("意图理解拒绝追问上下文")
	}
	if _, err := Understand(policy.Dialogue{}, Input{Question: text}, 24); err != ErrLength {
		t.Fatal("容量不足不得裁剪", err)
	}
	answer := Simulate(d)
	hint, err := VerifyIntent(text, answer)
	if err != nil || hint.Action != "code" || hint.Value != "pgdb" {
		t.Fatal("短码意图需要用户核对", err)
	}
	for _, raw := range []string{
		`{"action":"code","value":"pgdb","id":"1"}`,
		`{"action":"code","value":"pgdb","approved":true}`,
		`{"action":"code","value":"pgdb","word":"PostgreSQL"}`,
		`{"action":"code","value":"pgdb","value":"pgdb"}`,
		`{"action":"code","value":"pg"}`,
		`{"action":"code","value":"pgdb2"}`,
		`{"action":"code","value":null}`,
		`{"action":"save","value":"pgdb"}`,
		`{"action":"find","value":"pgdb"}`,
		`{"action":"done"}`, `{"action":"clarify","value":null}`,
		"已替你更新词典", Sample(d.Messages),
	} {
		if _, err := VerifyIntent(text, raw); err == nil {
			t.Fatal("越界、猜测或冒充成功的建议必须拒绝")
		}
	}
	if _, err := VerifyIntent("不要把简码改成 pgdb", answer); err == nil {
		t.Fatal("否定句不能产生修改提议")
	}
	for _, test := range []struct{ question, action, value string }{
		{"麻烦把刚查到的那条短码换成 pgdb", "code", "pgdb"},
		{"请把它的简码设为 hylw", "code", "hylw"},
		{"不要把这条的短码换成 abcd", "clarify", ""},
		{"把它的短码换成 abcd 或 bcde", "clarify", ""},
		{"把希望的短码换成 pgdb", "clarify", ""},
		{"查看词典？", "summary", ""}, {"查一下", "clarify", ""}, {"查找", "clarify", ""}, {"查一查？", "clarify", ""}, {"查一下知年", "find", "知年"}, {"我的词典现在怎么样？", "summary", ""}, {"有没有 PostgreSQL？", "find", "PostgreSQL"}, {"这是什么意思？", "clarify", ""},
	} {
		d, err := Understand(policy.Dialogue{}, Input{Question: test.question}, 4096)
		if err != nil {
			t.Fatal(err)
		}
		proposal, err := VerifyIntent(test.question, Simulate(d))
		if err != nil || proposal.Action != test.action || proposal.Value != test.value {
			t.Fatal("意图不符", err)
		}
	}
}
