package app

import (
	"bytes"
	"encoding/json/v2"
	"testing"
)

func maintenanceSession(t *testing.T, a *App) string {
	t.Helper()
	c := ChatStart{Decision: imeDecision(t, a), Mode: a.mode(), Open: a.mode() == "live"}
	id, err := a.StartChat(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Open {
		if _, err = a.AllowChatRead(t.Context(), ChatRead{Decision: imeDecision(t, a), Session: id}); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func TestDictionaryOrdinarySession(t *testing.T) {
	dir := t.TempDir()
	a := openApp(t, dir)
	id := maintenanceSession(t, a)
	for _, raw := range []string{`{"kind":"dictionary"}`, `{"kind":"document"}`} {
		var c ChatStart
		if err := json.Unmarshal([]byte(raw), &c, json.RejectUnknownMembers(true)); err == nil {
			t.Error("新建仍接受会话类型", raw)
		}
	}
	closeApp(t, a)
	a = openApp(t, dir)
	defer closeApp(t, a)
	list, err := a.ListChats(t.Context())
	if err != nil || len(list.Sessions) != 1 || list.Sessions[0].ID != id {
		t.Fatal("重开后丢失原会话", err)
	}
	raw, err := json.Marshal(list.Sessions[0])
	if err != nil || bytes.Contains(raw, []byte(`"kind"`)) {
		t.Fatal("历史仍有会话类型")
	}
	checkEdits := func(want bool) {
		t.Helper()
		v, e := a.ChatTurns(t.Context(), id)
		encoded, err := json.Marshal(v)
		if e != nil || err != nil || bytes.Contains(encoded, []byte(`"edits":true`)) != want || bytes.Contains(encoded, []byte("测试")) {
			t.Fatal("会话应仅标明有无待办记录，不读取或泄露词条", want)
		}
	}
	v := maintain(t, a, id, "新增快捷短语 测试 短码 cs", "")
	checkEdits(false)
	if v.Proposal == nil {
		t.Fatal("普通会话无法直接预览修改")
	}
	if _, err := a.FinishMaintenance(t.Context(), confirmCard(t, a, v, "save")); err != nil {
		t.Fatal("同一会话未能确认保存", err)
	}
	checkEdits(true)
}
