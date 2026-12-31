package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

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
