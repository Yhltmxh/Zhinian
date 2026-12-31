package app

import (
	"context"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 同一数据根既有两段对话，也有词表、可核实的建议和未确认的修改。
// 业务入口只把选定的完整问答交给传输，消息和既有备份都不得夹带正文。
func TestChatIgnoresDictionaryAndOtherSessionInSameRoot(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	a.imeDemo = true
	aID := setupChat(t, a)
	bID := dictionaryChat(t, a)
	v, rows := chosenTrial(t, f, "sample")
	commitRows(t, a, acceptRows(t, a, f.base, rows))
	allowVersion(t, a, 2)
	const draft = "LOCAL_CHANGE_ONLY"
	edit := startEdit(t, a, askDictionary(t, a, aID, "新增快捷短语 "+draft+" 短码 lco"), "")
	mention := askDictionary(t, a, aID, "有没有 PostgreSQL？")
	if len(mention.Candidates) != 1 || editView(t, a, edit).After.Text != draft {
		t.Fatal("缺少本机待办或可读候选")
	}
	const aText = "SESSION_A_ONLY"
	const bText = "SESSION_B_ONLY"
	const question = "FOLLOW_ONLY"
	reply := chat.Sample([]policy.Message{{Role: "system"}, {Role: "user", Content: aText}})
	foreign, e := a.SubmitChat(ctx, chatSend(t, a, bID, "5", bText, 0))
	if e != nil || a.runChats(ctx) != nil {
		t.Fatal("未能准备会话乙", e)
	}
	forbidden := []string{bText, draft, "知年评估", "znpg", "重庆银行", "PostgreSQL", "内部样本", "正文标记", v.Items[0].Ticket, edit.ID, aID, bID}
	calls := 0
	a.transfer = func(r model.Recipient, body string, late func(string) error) func(context.Context) model.Reply {
		calls++
		for _, p := range forbidden {
			if p != "" && strings.Contains(body, p) {
				t.Fatal("模型请求中混入会话外的内容或许可")
			}
		}
		if !strings.Contains(body, aText) || calls == 2 && (!strings.Contains(body, question) || !strings.Contains(body, reply)) {
			t.Fatal("遗漏批准问答")
		}
		return model.Fixed(reply)(r, body, late)
	}
	first, e := a.SubmitChat(ctx, chatSend(t, a, aID, "6", aText, 0))
	if e != nil || a.runChats(ctx) != nil {
		t.Fatal("未能准备会话甲", e)
	}
	for _, ref := range []string{foreign.ID, edit.ID, mention.Candidates[0].Ref, v.ID} {
		_, err := a.PreviewChat(ctx, ChatQuery{Session: aID, Revision: 1, Intake: chatIntake(t, a, aID), Input: chat.Input{Question: question, History: []string{ref}}})
		if err == nil || calls != 1 {
			t.Fatal("跨会话问答、本机操作或笔记候选被当作问答上文")
		}
		for _, p := range forbidden {
			if p != "" && strings.Contains(err.Error(), p) {
				t.Fatal("拒绝原因包含正文或工作标识")
			}
		}
	}
	if _, e = a.SubmitChat(ctx, chatSend(t, a, aID, "7", question, 1, first.ID)); e != nil || a.runChats(ctx) != nil || calls != 2 {
		t.Fatal("合法追问的派发次数不符", e)
	}
	forbidden = append(forbidden, aText, reply, question, v.Read, v.Store)
	ensureOmitted(t, currentMessages(t, a), forbidden...)
	jobs, e := a.ListChatJobs(ctx)
	if e != nil || jobs.Questions.All.Count != 3 || jobs.Overall.Count != 3 {
		t.Fatal("本机词典操作不应增加模型尝试", e)
	}
	ensureOmitted(t, jobs, aText, bText, reply, question, draft, "重庆银行", "PostgreSQL")
	checkLegacyBackup(t, a, forbidden)
	expectEmptyIME(t, f.target)
}
