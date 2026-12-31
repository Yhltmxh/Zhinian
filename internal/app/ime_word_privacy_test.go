package app

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 在有真实版本、决定和发布回执时，验证消息只含状态。旧备份只选独立合成资料库，
// 避免将用户另行选择备份的主库笔记本体误当作词条流程的副本。
func TestIMEWordPrivacy(t *testing.T) {
	f := noteFixture(t)
	a := f.a
	v, rows := chosenTrial(t, f, "sample")
	saved := commitRows(t, a, acceptRows(t, a, f.base, rows))
	ref := allowVersion(t, a, 2)
	_, cmd := exportOffer(t, a, exportQuery(t, a, ref, "first", ""))
	job := finishExport(t, a, cmd)
	revoked := v.Selection.Fields[1].Grant
	revokeIME(t, a, revoked)
	forbidden := []string{"重庆", "PostgreSQL", "内部样本", "正文标记", "知年评估", "znpg", "chong qing", "ime-result", "ime-note", "ime-reviews", exampleAnswer, v.ID, v.Read, v.Store, revoked, v.Items[0].Ticket, saved.Grant, ref.Read, cmd.Ticket, cmd.RequestKey}
	messages := currentMessages(t, a)
	if len(messages.Updates) != 1 || messages.Updates[0].ID != job.ID {
		t.Fatal("消息未保留已签收的状态引用")
	}
	ensureOmitted(t, messages, forbidden...)
	ensureOmitted(t, exportPanel(t, a), forbidden...)
	checkLegacyBackup(t, a, forbidden)
}

// 历史开关只允许既有的归档记录。解包核对本次备份按原规则选取的每一项。
func checkLegacyBackup(t *testing.T, a *App, forbidden []string) {
	t.Helper()
	ctx := t.Context()
	if _, err := a.data.OpenSources(t.TempDir(), false); err != nil {
		t.Fatal(err)
	}
	dir, id := a.location("sources", imeDecision(t, a).ExpectedIdentity)
	if _, err := a.AllowDirectory(ctx, DirectoryCommand{Decision: imeDecision(t, a), Kind: "sources", ID: dir.ID}); err != nil {
		t.Fatal(err)
	}
	for i, history := range []bool{false, true} {
		scope := policy.BackupScope{Target: strings.Repeat("7", 64), Sources: id, History: history}
		permit := backupChoice(t, a, []string{"b", "c"}[i], scope)
		var out bytes.Buffer
		z := newBackupZip(&out, "B"+strings.Repeat("6", 64), time.Now().UTC(), scope)
		if _, err := a.collectBackup(ctx, permit, z); err != nil {
			t.Fatal(err)
		}
		if err := z.finish(); err != nil {
			t.Fatal(err)
		}
		files := readBackupPackage(t, out.Bytes())
		if history != (files["records/policy.json"] != nil) {
			t.Fatal("未实际核对指定历史范围")
		}
		for name, body := range files {
			for i, s := range forbidden {
				if strings.Contains(name, s) || bytes.Contains(body, []byte(s)) {
					t.Errorf("旧备份出现合成隔离标记 %d，位于许可历史 %t", i, name == "records/policy.json")
				}
			}
		}
	}
}
