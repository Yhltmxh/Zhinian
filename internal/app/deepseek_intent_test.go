package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 用户可另选本机核对，不能将澄清当作建议，也不能用当前草稿替换原句。
func TestIsolatedClarificationUsesOriginalTurn(t *testing.T) {
	for _, tc := range []struct{ kind, text string }{
		{"code", explicitCode},
		{"ambiguous", "把它的短码改成 pgdb 或 abcd"},
		{"negative", "不要把它的短码改成 pgdb"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			ctx := t.Context()
			s := &trialReplies{answers: []string{`{"action":"clarify"}`}}
			a, wire := testIsolated(t, t.TempDir(), s, true)
			defer closeApp(t, a)
			defer a.Stop()
			id := startSession(t, a, "isolated")
			other := startSession(t, a, "isolated")
			saveRows(t, a, IMERef{}, syntheticRows())
			base := allowVersion(t, a, 1)
			ref := askDictionary(t, a, id, "查短码 zncs").Entries[0].Ref
			send, _ := isolatedChatPreview(t, a, id, policy.Understand, tc.text)
			job := submitIsolatedChat(t, a, send)
			if err := a.runChats(ctx); err != nil {
				t.Fatal(err)
			}
			query := func(session, mode, text, focus string) (DictionaryView, error) {
				return a.QueryDictionary(ctx, DictionaryQuestion{Session: session, Intake: dictionaryIntake(t, a, session), Hint: job.ID, Mode: mode, Text: text, Focus: focus})
			}
			if got, err := query(id, "", "", ""); err != nil || got.Status != "clarify" || got.Change != (chat.Change{}) {
				t.Fatal("单纯核对澄清就执行了原句", err)
			}
			if _, err := query(id, "original", "把它的短码改成 abcd", ref); err == nil {
				t.Fatal("用本机草稿替换了已签收的原句")
			}
			if _, err := query(other, "original", "", ref); err == nil {
				t.Fatal("借用了其他会话中的澄清")
			}
			if got, err := query(id, "original", "", ""); err != nil || got.Status != "clarify" || got.Change != (chat.Change{}) {
				t.Fatal("原句无对象时应请用户选定", err)
			}
			got, err := query(id, "original", "", ref)
			if err != nil || a.ConfirmDelivery(ctx, got) != nil {
				t.Fatal("不能在本机复核原句", err)
			}
			if tc.kind == "code" {
				if got.Status != "ok" || len(got.Entries) != 1 || got.Entries[0].Ref != ref || got.Change.Code != "pgdb" {
					t.Fatal("未按原句与原对象生成拟改项")
				}
			} else if got.Status != "clarify" || got.Change != (chat.Change{}) || len(got.Entries) != 0 || got.plan.focus != "" {
				t.Fatal("本机仍有歧义却预填了对象或改值")
			}
			if v, err := a.ReadDictionary(ctx, id, got.Check); err != nil || v.Change.Code != "" || v.Status != got.Status {
				t.Fatal("重查应复核原任务且不带出改值", err)
			}
			if edits, err := a.ListDictionaryEdits(ctx, id); err != nil || len(edits.Items) != 0 {
				t.Fatal("核对原句创建了待办", err)
			}
			revokeIME(t, a, base.Read)
			allowVersion(t, a, 1)
			if a.ConfirmDelivery(ctx, got) == nil {
				t.Fatal("撤权重授后交付了旧结果")
			}
			if tc.kind == "code" {
				if _, err := query(id, "original", "", ref); err == nil {
					t.Fatal("撤权后仍接受旧对象")
				}
				fresh := askDictionary(t, a, id, "查短码 zncs").Entries[0].Ref
				if v, err := query(id, "original", "", fresh); err != nil || v.Change.Code != "pgdb" {
					t.Fatal("重选后未能继续核对原句", err)
				}
			}
			view := trialTurns(t, a, id, 1)
			if h := view.Turns[0].Hint; h == nil || *h != (chat.Intent{Action: "clarify"}) || view.Usage.All.Count != 1 || view.Usage.All.Total.Known != "150" {
				t.Fatal("核对原句改写了建议或用量")
			}
			s.check(t, wire, 1)
		})
	}
}

func TestIsolatedIntentRechecksExactTarget(t *testing.T) {
	for _, tc := range []struct{ kind, text string }{
		{"first", "麻烦把刚查到的那条短码换成 pgdb"},
		{"other", "刚那条的简码我想换一个，就用 pgdb 吧"},
		{"revoke", "先把刚刚那条短码换成 pgdb"},
		{"edit", "麻烦把刚查到的那条短码换成 pgdb"},
		{"restart", "麻烦把刚查到的那条短码换成 pgdb"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			ctx := t.Context()
			s := &trialReplies{answers: []string{`{"action":"code","value":"pgdb"}`}}
			a, wire := testIsolated(t, t.TempDir(), s, true)
			defer closeApp(t, a)
			id := startSession(t, a, "isolated")
			other := startSession(t, a, "isolated")
			rows := syntheticRows()
			rows[1].Text, rows[1].Code = "知年评估", "znpg"
			saveRows(t, a, IMERef{}, rows)
			base := allowVersion(t, a, 1)
			// 新建词条的稳定编号由词表生成，后续比较以实际保存的第一版为准。
			rows = openVersion(t, a, base).Rows
			foreign := askDictionary(t, a, other, "查短码 znpg").Entries[0].Ref
			hit := askDictionary(t, a, id, "查短码 znpg")
			if len(hit.Entries) != 1 || hit.Entries[0].Row != rows[1] || len(hit.Candidates) != 0 {
				t.Fatal("查询目标不唯一")
			}
			ref := hit.Entries[0].Ref
			send, v := isolatedChatPreview(t, a, id, policy.Understand, tc.text)
			if len(v.Messages) != 2 || v.Messages[1].Content != tc.text {
				t.Fatal("理解本句混入历史")
			}
			if a.ConfirmDelivery(ctx, hit) == nil {
				t.Fatal("许可变化后仍交付旧查询")
			}
			job := submitIsolatedChat(t, a, send)
			if err := a.runChats(ctx); err != nil {
				t.Fatal(err)
			}
			raw := s.check(t, wire, 1)[0]
			for _, excluded := range []string{rows[1].Text, rows[1].Code, ref, rows[1].ID, id, hit.Check, base.Read} {
				if strings.Contains(raw, excluded) {
					t.Fatal("将本机目标交给模型")
				}
			}
			view := trialTurns(t, a, id, 1)
			if view.Turns[0].Hint == nil || view.Turns[0].Hint.Action != "code" {
				t.Fatal("未核实本句操作")
			}
			if _, err := a.QueryDictionary(ctx, DictionaryQuestion{Session: id, Intake: dictionaryIntake(t, a, id), Hint: job.ID, Mode: "original", Focus: ref}); err == nil {
				t.Fatal("已有改码建议时不能借澄清入口跳过确认")
			}
			query := func(session, focus string) (DictionaryView, error) {
				return a.QueryDictionary(ctx, DictionaryQuestion{Session: session, Intake: dictionaryIntake(t, a, session), Hint: job.ID, Focus: focus})
			}
			if v, err := query(id, ""); err != nil || v.Status != "clarify" || len(v.Entries) != 0 || v.Change.Code != "" {
				t.Fatal("缺少本机引用时未要求澄清", err)
			}
			if _, err := query(other, ref); err == nil {
				t.Fatal("借用其他会话的意图")
			}
			if _, err := query(id, foreign); err == nil {
				t.Fatal("借用其他会话的对象")
			}
			switch tc.kind {
			case "revoke":
				revokeIME(t, a, base.Read)
				allowVersion(t, a, 1)
			case "edit":
				rows[1].Code = "changed"
				saveRows(t, a, base, rows)
				allowVersion(t, a, 2)
			case "restart":
				a.Stop()
				var err error
				a, err = NewIsolated(a.data, wire)
				if err != nil {
					t.Fatal(err)
				}
			}
			defer a.Stop()
			got, err := query(id, ref)
			if tc.kind != "first" && tc.kind != "other" {
				if err == nil || len(got.Entries) != 0 {
					t.Fatal("沿用失效目标")
				}
				again := askDictionary(t, a, id, "查短码 "+rows[1].Code)
				got, err = query(id, again.Entries[0].Ref)
				if err != nil || got.Change.Code != "pgdb" {
					t.Fatal("重查后不能按权复用已保存建议", err)
				}
				s.check(t, wire, 1)
				return
			}
			if err != nil || got.Change.Code != "pgdb" || len(got.Entries) != 1 || got.Entries[0].Row != rows[1] || a.ConfirmDelivery(ctx, got) != nil {
				t.Fatal("确认理解后没有复查原对象", err)
			}
			edit := editView(t, a, startEdit(t, a, got, ref))
			before := rows[1]
			rows[1].Code = "pgdb"
			if edit.Blocked || edit.Before == nil || *edit.Before != before || edit.After == nil || *edit.After != rows[1] {
				t.Fatal("改码差异不正确")
			}
			if l, e := a.ListIME(ctx); e != nil || l.Revision != 1 {
				t.Fatal("确认前就修改了词典", e)
			}
			saved := commitRows(t, a, editSave(t, a, edit))
			if saved.Version != 2 {
				t.Fatal("没有按原待办形成唯一新版")
			}
			if v := askDictionary(t, a, id, "查短码 pgdb"); v.Status != "unreadable" || len(v.Entries) != 0 {
				t.Fatal("保存不能授予阅读")
			}
			actual := openVersion(t, a, allowVersion(t, a, 2))
			if !slices.Equal(actual.Rows, rows) {
				t.Fatal("修改了目标短码以外的内容")
			}
			if v := askDictionary(t, a, id, "查短码 pgdb"); v.Version != 2 || len(v.Entries) != 1 || v.Entries[0].Row != actual.Rows[1] {
				t.Fatal("词表与对话读取了不同版本")
			}
			if ids, e := a.data.SnapshotIDs("ime-exports"); e != nil || len(ids) != 0 {
				t.Fatal("改码连带了导出", e)
			}
			s.check(t, wire, 1)
		})
	}
}
