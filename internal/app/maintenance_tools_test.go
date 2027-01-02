package app

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 接收端只看到本句和两个受限工具。后台从签收回执还原工具，不相信网页传回的模型参数。
func TestDictionaryNativeTools(t *testing.T) {
	ctx := t.Context()
	var calls atomic.Int32
	service, stop, err := model.NewServiceTrial(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		b, _ := io.ReadAll(io.LimitReader(r.Body, 256<<10))
		raw := string(b)
		if !strings.Contains(raw, `"tools":[`) || !strings.Contains(raw, `"name":"dictionary_query"`) || !strings.Contains(raw, `"name":"dictionary_update"`) || strings.Contains(raw, "知年测试短语") || strings.Contains(raw, "response_format") || strings.Contains(raw, `"stream":true`) || strings.Count(raw, `"role":`) != 2 {
			t.Error("请求范围不符")
		}
		name, args := "dictionary_query", `{"action":"find","term":"zncs"}`
		if n > 1 {
			name, args = "dictionary_update", `{"action":"change_code","target":"current","code":"sh"}`
			if strings.Contains(raw, "zncs") || strings.Contains(raw, "subject") {
				t.Error("第二句附带了历史")
			}
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"r%d","object":"chat.completion","model":"deepseek-flash","choices":[{"index":0,"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":%q,"arguments":%q}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`, n, name, args)
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	a := NewDeepSeek(openApp(t, t.TempDir()).data, service)
	defer closeApp(t, a)
	defer a.Stop()
	enableService(t, a)
	id := maintenanceSession(t, a)
	saveRows(t, a, IMERef{}, syntheticRows())
	allowVersion(t, a, 1)
	q := ChatQuery{Session: id, Intake: chatIntake(t, a, id), Input: chat.Input{Question: "查短码 zncs"}}
	if v, err := a.PreviewChat(ctx, q); err != nil || v.Template != "ask-v1" || a.ConfirmDelivery(ctx, v) != nil {
		t.Fatal("普通问答混入词典工具", err)
	}
	for _, bad := range []ChatQuery{
		{Tools: true, Step: policy.Ask},
		{Tools: true, Step: policy.Understand, Stream: true},
		{Tools: true, Step: policy.Understand, Subject: "明文词条"},
		{Tools: true, Step: policy.Understand, Input: chat.Input{History: []string{id}}},
		{Subject: id},
		{Subject: id, Step: policy.Understand},
	} {
		bad.Session, bad.Intake, bad.Question = id, chatIntake(t, a, id), q.Question
		if _, err := a.PreviewChat(ctx, bad); err == nil {
			t.Fatal("词典工具与问答、流式或无效引用混用")
		}
	}
	if calls.Load() != 0 {
		t.Fatal("仅预览不应外发")
	}
	invoke := func(i uint64, question, focus string) DictionaryView {
		t.Helper()
		q := ChatQuery{Session: id, Step: policy.Understand, Tools: true, Subject: focus, Revision: i, Intake: chatIntake(t, a, id), Input: chat.Input{Question: question}}
		v, e := a.PreviewChat(ctx, q)
		if e != nil || v.Template != "dictionary-tools-v2" || a.ConfirmDelivery(ctx, v) != nil {
			t.Fatal("未绑定工具模板", e, v.Template)
		}
		cmd := ChatSubmission{ChatQuery: q, Decision: imeDecision(t, a), Scope: v.Scope, Ticket: v.Ticket, Dispatch: true, Stage: true, Charge: true}
		job, e := a.SubmitChat(ctx, cmd)
		if e != nil {
			t.Fatal(e)
		}
		if e = a.runChats(ctx); e != nil {
			t.Fatal(e)
		}
		turns := trialTurns(t, a, id, int(i+1))
		turn := turns.Turns[i]
		if turn.Task.State != "completed" || turn.Hint == nil || turn.Answer != "" {
			t.Fatal("未取得原生工具回执", turn.Task.State)
		}
		if focus != "" {
			wrong := askDictionary(t, a, id, "查短码 znhx").Entries[0].Ref
			if _, e := a.QueryDictionary(ctx, DictionaryQuestion{Session: id, Mode: "maintenance", Intake: dictionaryIntake(t, a, id), Hint: job.ID, Focus: wrong}); e == nil {
				t.Fatal("接收后替换了原指向")
			}
		}
		result, e := a.QueryDictionary(ctx, DictionaryQuestion{Session: id, Mode: "maintenance", Intake: dictionaryIntake(t, a, id), Hint: job.ID, Focus: focus})
		if e != nil || a.ConfirmDelivery(ctx, result) != nil {
			t.Fatal("工具未通过后台复核", e)
		}
		return result
	}
	v := invoke(0, "查短码 zncs", "")
	if len(v.Entries) != 1 {
		t.Fatal("未查到目标")
	}
	v = invoke(1, "太长了，以后敲 sh 就出这句吧", v.Entries[0].Ref)
	if len(v.Entries) != 1 || v.Change.Code != "sh" || v.Proposal == nil || v.Proposal.After.Code != "sh" || calls.Load() != 2 {
		t.Fatal("未按当前指代改码或发生额外请求")
	}
	turns := trialTurns(t, a, id, 2)
	for _, turn := range turns.Turns {
		if !turn.Tools || turn.Hint == nil || turn.Hint.Action != "tool" {
			t.Fatal("工具结果被错误地归入普通问答")
		}
		next := ChatQuery{Session: id, Intake: chatIntake(t, a, id), Revision: 2, Input: chat.Input{Question: "接着聊", History: []string{turn.Job}}}
		if _, e := a.PreviewChat(ctx, next); e == nil {
			t.Fatal("手工指定词典轮次也不能组成问答上文")
		}
	}
	other := maintenanceSession(t, a)
	if _, e := a.QueryDictionary(ctx, DictionaryQuestion{Session: other, Mode: "maintenance", Intake: dictionaryIntake(t, a, other), Hint: turns.Turns[0].Job}); e == nil {
		t.Fatal("另一会话不能引用工具回执")
	}
	if h, e := a.ListIME(ctx); e != nil || h.Revision != 1 || calls.Load() != 2 {
		t.Fatal("工具绕过确认写入")
	}
}
