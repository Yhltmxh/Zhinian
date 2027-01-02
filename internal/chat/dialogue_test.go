package chat

import (
	"fmt"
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

// 工作台最多带最近 32 对。服务层仍须独立拒绝越界和容量不足，不能从开头补齐或裁剪正文。
func TestPrepareRecentHistoryBoundary(t *testing.T) {
	var rows []Turn
	var ids []string
	for n := range 35 {
		id := fmt.Sprintf("%064x", n+1)
		rows = append(rows, Turn{Job: id, Input: Input{Question: fmt.Sprintf("问题 %d", n)}, Answer: fmt.Sprintf("回复 %d", n)})
		ids = append(ids, id)
	}
	q := Input{Question: "继续", History: ids[3:]}
	got, err := Prepare(q, rows, 65536-2048)
	if err != nil || len(got) != 66 || got[65].Content != q.Question {
		t.Fatal("没有保留完整的最近 32 轮", err)
	}
	for i, row := range rows[3:] {
		a, b := got[2*i+1], got[2*i+2]
		if a.Role != "user" || b.Role != "assistant" || a.Content != row.Question || b.Content != row.Answer {
			t.Fatal("包含了过早内容或次序错乱", i)
		}
	}
	if _, err = Prepare(q, rows, 512); err != ErrLength {
		t.Fatal("越过容量上限", err)
	}
	q.History = ids[2:]
	if _, err = Prepare(q, rows, 65536-2048); err != ErrInput {
		t.Fatal("越过轮次上限", err)
	}
}
