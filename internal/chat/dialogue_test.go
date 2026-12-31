package chat

import (
	"strings"
	"testing"
)

func TestPrepareIncludesOnlyOrderedCompletePairs(t *testing.T) {
	first, second := strings.Repeat("a", 64), strings.Repeat("b", 64)
	turns := []Turn{{Job: first, Input: Input{Question: "B 是骑车"}, Answer: "收到"}, {Job: second, Input: Input{Question: "未选标记"}, Answer: "不随追问发送"}}
	in := Input{Question: "B 是什么？", History: []string{first}}
	m, err := Prepare(in, turns, 4096)
	if err != nil || len(m) != 4 || m[0].Role != "system" || m[1].Role != "user" || m[1].Content != "B 是骑车" || m[2].Role != "assistant" || m[2].Content != "收到" || m[3].Content != in.Question || m[3].Role != "user" {
		t.Fatal("应固定角色并保留明确选中的完整一轮", err)
	}
	for _, bad := range [][]string{{second, first}, {first, first}, {"unknown"}} {
		if _, err := Prepare(Input{Question: in.Question, History: bad}, turns, 4096); err == nil {
			t.Error("不能替用户改序或换入其他会话")
		}
	}
	turns[0].Answer = ""
	if _, err := Prepare(in, turns, 4096); err == nil {
		t.Error("缺回答不能作为上文")
	}
	if _, err := Prepare(Input{Question: "问题"}, nil, 1); err == nil {
		t.Error("超限不能截断发送")
	}
}
