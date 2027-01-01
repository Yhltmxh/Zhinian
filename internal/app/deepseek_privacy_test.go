package app

import (
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 在同一个隔离根中放入词表、已读建议、两个会话和一次理解建议。
// 用实收正文核对选中的一轮，随后解包旧备份，不能靠工作台上没有展示来推断隔离。
func TestIsolatedUsageAndPrivacyAcrossPurposes(t *testing.T) {
	const (
		foreign     = "另一会话的合成提问"
		otherAnswer = "另一会话的合成回答"
		first       = "此地通行的是红色摆渡船"
		answer      = "红船靠岸后再上船。"
		unchecked   = "跳过这段橙色的原话"
		second      = "橘色合成回答"
		sentence    = "麻烦把刚查到的那条短码换成 pgdb"
		proposed    = `{"action":"code","value":"pgdb"}`
		last        = "请重复我选的那一轮"
		reply       = "选择的是红色摆渡船。"
	)
	f := trialNoteCase(t, trialObject)
	a, ctx := f.a, t.Context()
	word, _ := f.receive(t)
	saved := f.authorize(t, f.pending(t, word))
	f.replies.mu.Lock()
	f.replies.answers = append(f.replies.answers, otherAnswer, answer, second, proposed, reply)
	f.replies.mu.Unlock()
	id := startSession(t, a, "isolated")
	other := startSession(t, a, "isolated")
	send := func(session, purpose, text string, history ...string) ModelJob {
		t.Helper()
		cmd, _ := isolatedChatPreview(t, a, session, purpose, text, history...)
		job := submitIsolatedChat(t, a, cmd)
		if e := a.runChats(ctx); e != nil {
			t.Fatal(e)
		}
		return job
	}
	foreignTask := send(other, policy.Ask, foreign)
	firstTask := send(id, policy.Ask, first)
	send(id, policy.Ask, unchecked)
	hit := askDictionary(t, a, id, "查短码 znpg")
	if len(hit.Entries) != 1 {
		t.Fatal("缺少本机查询结果")
	}
	hint := send(id, policy.Understand, sentence)
	end := send(id, policy.Ask, last, firstTask.ID)
	v := trialTurns(t, a, id, 4)
	if v.Turns[2].Hint == nil || v.Turns[2].Hint.Value != "pgdb" || v.Turns[3].Answer != reply || v.Turns[3].Job != end.ID {
		t.Fatal("三种用途互相干扰")
	}
	raw := f.replies.check(t, f.wire, 6)
	for _, must := range []string{first, answer, last} {
		if !strings.Contains(raw[5], must) {
			t.Fatal("遗漏批准的完整一轮")
		}
	}
	forbidden := []string{foreign, otherAnswer, unchecked, second, sentence, "pgdb", "重庆", "PostgreSQL", "内部样本", "正文标记", "知年评估", "znpg", "zhong qing", hit.Entries[0].Ref, saved.Read, saved.Store, word.ID, hint.ID, foreignTask.ID, "NEVER_KEEP_TRACE", "Bearer ", "ZHINIAN-OFFLINE-", "合成词典", "合成全局", f.file}
	for _, s := range forbidden {
		if s == "" || strings.Contains(raw[5], s) {
			t.Fatal("未选内容或本机引用混入实收")
		}
	}
	jobs, e := a.ListChatJobs(ctx)
	sum := jobs.Overall
	if e != nil || jobs.Gap || len(jobs.Jobs) != 5 || jobs.Questions.All.Count != 4 || jobs.Words.Count != 1 || jobs.Intent.All.Count != 1 || sum.Count != 6 || sum.Input.Known != "735" || sum.Output.Known != "195" || sum.Total.Known != "930" || sum.Input.Missing+sum.Output.Missing+sum.Total.Missing+sum.Uncertain != 0 || len(jobs.Models) != 2 {
		t.Fatal("三种用途的合计不等于六个独立尝试")
	}
	expected := map[string]string{"deepseek-flash": "622", "deepseek-v4-pro": "308"}
	for _, m := range jobs.Models {
		if m.Totals.Total.Known != expected[m.Model] {
			t.Fatal("按原模型归集不符")
		}
		delete(expected, m.Model)
	}
	ensureOmitted(t, jobs, first, answer, foreign, otherAnswer, unchecked, second, sentence, last, reply, "重庆", "PostgreSQL", "pgdb", "合成全局", "合成词典", "NEVER_KEEP_TRACE")
	forbidden = append(forbidden, first, answer, last, reply, id, other, firstTask.ID, end.ID, word.Approval, policy.ResponseGrant(word.Approval), hint.Approval, "deepseek-flash", "deepseek-v4-pro", "trial-request-", "api.deepseek.com", "model-response")
	ensureOmitted(t, currentMessages(t, a), forbidden...)
	checkLegacyBackup(t, a, forbidden)
	f.replies.check(t, f.wire, 6)
	expectEmptyIME(t, f.target)
}
