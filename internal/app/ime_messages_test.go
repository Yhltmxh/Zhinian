package app

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"
)

func TestIMEExportMessages(t *testing.T) {
	a, _, root := exportFixture(t)
	one, two := saveIMESamples(t, a)
	_, cmd := exportOffer(t, a, exportQuery(t, a, one, "first", ""))
	j := queueExport(t, a, cmd)
	if p := currentMessages(t, a); len(p.Updates) != 0 || len(p.Todos) != 0 {
		t.Fatal("未处理的签收进入消息")
	}
	ctx := t.Context()
	if err := a.runIMEExport(ctx); err != nil {
		t.Fatal(err)
	}
	p := currentMessages(t, a)
	if p.IMEUnavailable || len(p.Todos) != 0 || len(p.Updates) != 1 || p.Updates[0].Kind != "ime" || p.Updates[0].ID != j.ID || p.Updates[0].Event != "exported" {
		t.Fatal("缺少成品回执引用")
	}
	_, next := exportOffer(t, a, exportQuery(t, a, two, "unknown", ""))
	k := queueExport(t, a, next)
	if _, err := a.CancelIMEExport(ctx, IMEExportCancel{ID: k.ID, Grant: k.Grant}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, j.ID, "zhinian_phrase.txt"), []byte("人工改动"), 0600); err != nil {
		t.Fatal(err)
	}
	before := currentMessages(t, a)
	if len(before.Updates) != 2 || before.Updates[0].ID != k.ID || before.Updates[0].Event != "cancelled" {
		t.Fatal("消息未按原进度排序或擅自核读目标")
	}
	if p := exportPanel(t, a); p.Blocked != "changed" {
		t.Fatal("未发现成品外改")
	}
	if a.ConfirmDelivery(ctx, before) == nil {
		t.Fatal("补记暂停后仍交付成功消息")
	}
	result := currentMessages(t, a)
	if len(result.Updates) != 1 || len(result.Todos) != 1 || result.Todos[0].ID != j.ID || result.Todos[0].Event != "review" {
		t.Fatal("没有按同一编号将暂停任务移入待办")
	}
	b, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{root, j.Target, j.Grant, one.Read, cmd.Ticket, cmd.RequestKey, "知年", "人工改动", "zhinian_phrase"} {
		quoted, err := json.Marshal(secret)
		if err != nil || bytes.Contains(b, quoted[1:len(quoted)-1]) {
			t.Fatal("消息含有正文或授权信息")
		}
	}
}

func TestIMEExportMessagesUnavailable(t *testing.T) {
	a, data, _ := exportFixture(t)
	one, _ := saveIMESamples(t, a)
	_, c := exportOffer(t, a, exportQuery(t, a, one, "first", ""))
	j := finishExport(t, a, c)
	dir := filepath.Join(data, "private")
	if err := os.WriteFile(filepath.Join(dir, "backups"), []byte("阻止枚举"), 0600); err != nil {
		t.Fatal(err)
	}
	p := currentMessages(t, a)
	if !p.BackupsUnavailable || p.IMEUnavailable || len(p.Updates) != 1 || p.Updates[0].ID != j.ID {
		t.Fatal("备份异常影响了词表消息")
	}
	revokeIME(t, a, one.Read)
	if a.ConfirmDelivery(t.Context(), p) == nil {
		t.Fatal("备份异常绕过了词表权限复核")
	}
	if err := os.MkdirAll(filepath.Join(dir, imeTasks, "unexpected"), 0700); err != nil {
		t.Fatal(err)
	}
	q := currentMessages(t, a)
	if !q.IMEUnavailable || len(q.Updates) != 0 || len(q.Todos) != 0 || q.JobsUnavailable {
		t.Fatal("未知记录未单独标为不可用")
	}
}

func TestIMEExportMessagesDoNotPersist(t *testing.T) {
	a, _, _ := exportFixture(t)
	one, _ := saveIMESamples(t, a)
	_, cmd := exportOffer(t, a, exportQuery(t, a, one, "first", ""))
	j := finishExport(t, a, cmd)
	// 模拟刚发现成品外改，但暂停记录还未落盘。消息只能反映待核对，不得代替核查入口补写。
	a.imeHold = j.ID
	p := currentMessages(t, a)
	if len(p.Todos) != 1 || p.Todos[0].ID != j.ID || p.Todos[0].Event != "review" || len(p.Updates) != 0 {
		t.Fatal("未反映尚未落稳的异常")
	}
	if ids, err := a.data.SnapshotIDs(imeHolds); err != nil || len(ids) != 0 || a.imeHold != j.ID {
		t.Fatal("查看消息使暂停落盘", err)
	}
}
