package httpui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/local"
)

func TestReviewBackupPairingAndOriginalFile(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		data, vault, target := t.TempDir(), t.TempDir(), t.TempDir()
		d, err := local.OpenWorkspaceWithBackup(data, vault, "", target)
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		var code string
		s := New(host, func(x string) error { code = x; return nil })
		s.App = app.New(d)
		if err := s.PairingCode(); err != nil {
			t.Fatal(err)
		}
		token := paired(t, s, code)
		var p app.BackupPanel
		archiveAPI(t, s, token, "backups", nil, 200, &p)
		archiveAPI(t, s, token, "permissions/directory", app.DirectoryCommand{Decision: basis(t, s, token, "1"), Kind: "vault", ID: p.Vault.ID}, 200, nil)
		submit := app.BackupCommand{Decision: basis(t, s, token, "2"), Vault: p.Vault.ID, Target: p.Target.ID}
		var j app.BackupJob
		archiveAPI(t, s, token, "backups", submit, 202, &j)
		// 签收后、实际复制前同名文件已出现，原件和失败证据均须保留。
		dir := filepath.Join(target, "ZhinianBackups")
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, j.ID+".zip")
		if err := os.WriteFile(path, []byte("占位原件"), 0600); err != nil {
			t.Fatal(err)
		}
		worker := make(chan error, 1)
		go func() { worker <- s.App.Run(t.Context()) }()
		synctest.Wait()
		defer func() {
			s.App.Stop()
			if err := <-worker; err != nil {
				t.Fatal(err)
			}
		}()
		archiveAPI(t, s, token, "backups", nil, 200, &p)
		if len(p.Jobs) != 1 || !p.Jobs[0].Review || p.Jobs[0].Report == "" || p.Jobs[0].Reviewed {
			t.Fatal("没有产生待核对的原备份")
		}
		failed := p.Jobs[0]
		c := app.ReviewBackupCommand{Decision: basis(t, s, token, "3"), ID: j.ID, Report: failed.Report, Confirm: true}
		const review = "backups/review"
		checks := 0
		s.now = func() time.Time {
			checks++
			if checks >= 3 {
				return time.Now().Add(time.Hour)
			}
			return time.Now()
		}
		archiveAPI(t, s, token, review, c, 401, nil)
		if _, err := os.Stat(filepath.Join(data, "private", "backupreviews", j.ID)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("中途到期仍保存了决定")
		}
		s.now = time.Now
		for range 2 {
			if body := archiveAPI(t, s, token, review, c, 200, nil); body != `{"reviewed":true}` {
				t.Fatal("回执应只确认人工核对")
			}
		}
		var again app.BackupJob
		archiveAPI(t, s, token, "backups", submit, 202, &again)
		failed.Reviewed = true
		if again != failed || again.State != "failed" {
			t.Fatal("重查没有保留原进度和人工核对")
		}
		var messages app.MessageList
		archiveAPI(t, s, token, "messages", nil, 200, &messages)
		if len(messages.Todos) != 0 || len(messages.Updates) != 1 || messages.Updates[0].ID != j.ID || messages.Updates[0].Event != "failed" {
			t.Fatal("未移到普通未完成消息")
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != "占位原件" {
			t.Fatal("原件被替换")
		}
	})
}

func TestReviewBackupRequiresCurrentSessionAndDecision(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	const path = "backups/review"
	d := basis(t, s, token, "1")
	fields := map[string]any{
		"requestKey": d.RequestKey, "expectedIdentity": d.ExpectedIdentity, "expectedRevision": d.ExpectedRevision,
		"id": "B" + strings.Repeat("0", 64), "report": strings.Repeat("1", 64), "confirm": true,
	}
	archiveAPI(t, s, "", path, fields, 401, nil)
	archiveAPI(t, s, token, path, nil, 404, nil)
	for _, name := range []string{"requestKey", "expectedIdentity", "expectedRevision", "id", "report", "confirm"} {
		old := fields[name]
		delete(fields, name)
		archiveAPI(t, s, token, path, fields, 400, nil)
		fields[name] = nil
		archiveAPI(t, s, token, path, fields, 400, nil)
		fields[name] = old
	}
	fields["confirm"] = false
	archiveAPI(t, s, token, path, fields, 400, nil)
	fields["confirm"] = true
	fields["path"] = "private-marker"
	if b := archiveAPI(t, s, token, path, fields, 400, nil); strings.Contains(b, "private-marker") {
		t.Fatal("回显输入")
	}
	delete(fields, "path")
	archiveAPI(t, s, token, path, fields, 404, nil)
	calls := 0
	s.now = func() time.Time {
		calls++
		if calls > 1 {
			return time.Now().Add(time.Hour)
		}
		return time.Now()
	}
	archiveAPI(t, s, token, path, fields, 401, nil)
}
