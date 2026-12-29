package httpui

import (
	"encoding/json/v2"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/local"
)

func TestPairedBackupRequiresExplicitScope(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	vault, target := t.TempDir(), t.TempDir()
	d, err := local.OpenWorkspaceWithBackup(t.TempDir(), vault, "", target)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var code string
	s := New(host, func(x string) error { code = x; return nil })
	s.App = app.New(d)
	defer s.App.Stop()
	if err := s.PairingCode(); err != nil {
		t.Fatal(err)
	}
	token := paired(t, s, code)
	archiveAPI(t, s, "", "backups", nil, 401, nil)
	archiveAPI(t, s, "", "backups", struct{}{}, 401, nil)
	var p app.BackupPanel
	body := archiveAPI(t, s, token, "backups", nil, 200, &p)
	if p.Target.ID == "" || p.Vault.ID == "" || len(p.Jobs) != 0 || strings.Contains(body, target) || strings.Contains(body, vault) {
		t.Fatal("选择未绑定或泄露路径")
	}
	c := app.BackupCommand{Decision: basis(t, s, token, "1"), Vault: p.Vault.ID, Target: p.Target.ID}
	archiveAPI(t, s, token, "backups", c, 403, nil)
	archiveAPI(t, s, token, "permissions/directory", app.DirectoryCommand{Decision: basis(t, s, token, "2"), Kind: "vault", ID: p.Vault.ID}, 200, nil)
	c.Decision = basis(t, s, token, "3")
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"expectedIdentity", "expectedRevision", "history", "attachments", "requestKey", "target", "vault"} {
		old := fields[f]
		delete(fields, f)
		archiveAPI(t, s, token, "backups", fields, 400, nil)
		fields[f] = nil
		archiveAPI(t, s, token, "backups", fields, 400, nil)
		fields[f] = old
	}
	fields["path"] = target
	if strings.Contains(archiveAPI(t, s, token, "backups", fields, 400, nil), target) {
		t.Fatal("回显外部路径")
	}
	var j, again app.BackupJob
	archiveAPI(t, s, token, "backups", c, 202, &j)
	archiveAPI(t, s, token, "backups", c, 202, &again)
	if j.ID == "" || j.State != "queued" || j.ID != again.ID || j.Grant == "" || j.Attachments || j.History {
		t.Fatal("签收失去范围或原键失效")
	}
	archiveAPI(t, s, token, "backups", nil, 200, &p)
	if len(p.Jobs) != 1 || p.Jobs[0].ID != j.ID || p.Vault.Grant == "" {
		t.Fatal("任务列表丢失")
	}
	if !strings.Contains(archiveAPI(t, s, token, "imports/examples", basis(t, s, token, "4"), 409, nil), "backup_busy") {
		t.Fatal("未说明暂停预检的原因")
	}
	revoke := app.RevokeCommand{Decision: basis(t, s, token, "5"), Grant: p.Vault.Grant, Backup: j.ID}
	archiveAPI(t, s, token, "permissions/revoke", revoke, 409, nil)
	revoke.Grant = j.Grant
	revoke.Backup = "B" + strings.Repeat("0", 64)
	archiveAPI(t, s, token, "permissions/revoke", revoke, 409, nil)
	revoke.Backup = j.ID
	archiveAPI(t, s, token, "permissions/revoke", revoke, 200, nil)
	archiveAPI(t, s, token, "permissions/revoke", revoke, 200, nil)
	archiveAPI(t, s, token, "backups", nil, 200, &p)
	if p.Vault.Grant == "" {
		t.Fatal("撤销备份误伤目录读权")
	}
}
