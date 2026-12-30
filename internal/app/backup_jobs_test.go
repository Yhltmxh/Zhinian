package app

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

func openBackupApp(t *testing.T, data, vault, target string) *App {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	d, err := local.OpenWorkspaceWithBackup(data, vault, "", target)
	if err != nil {
		t.Fatal(err)
	}
	return New(d)
}

func panelForTest(t *testing.T, a *App) BackupPanel {
	t.Helper()
	p, err := a.Backups(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ConfirmDelivery(t.Context(), p); err != nil {
		t.Fatal("同修订范围未交付", err)
	}
	return p
}

func chooseBackup(t *testing.T, a *App, readKey, backupKey string) BackupCommand {
	t.Helper()
	panel := panelForTest(t, a)
	if panel.Vault.Grant == "" {
		if _, err := a.AllowDirectory(t.Context(), DirectoryCommand{Decision: decide(t, a, readKey), Kind: "vault", ID: panel.Vault.ID}); err != nil {
			t.Fatal(err)
		}
	}
	return BackupCommand{Decision: decide(t, a, backupKey), Target: panel.Target.ID, Vault: panel.Vault.ID, Attachments: true, History: true}
}

func TestManualBackupSelectionAndDeduplication(t *testing.T) {
	ctx := t.Context()
	data, vault, target := t.TempDir(), t.TempDir(), t.TempDir()
	a := openBackupApp(t, data, vault, target)
	defer closeApp(t, a)
	defer a.Stop()
	p := panelForTest(t, a)
	if !digestID.MatchString(p.Target.ID) || p.Target.Name != filepath.Base(target) || len(p.Jobs) != 0 || p.Isolated != 0 || p.Vault.Grant != "" {
		t.Fatal("启动前选择不符")
	}
	if _, err := a.SubmitBackup(ctx, BackupCommand{Decision: decide(t, a, "1"), Target: p.Target.ID, Vault: p.Vault.ID}); !errors.Is(err, ErrDenied) {
		t.Fatal("没有读权的主库获准备份", err)
	}
	c := chooseBackup(t, a, "2", "3")
	if a.ConfirmDelivery(ctx, p) == nil {
		t.Fatal("交付过期的目录或授权")
	}
	for _, change := range []func(*BackupCommand){
		func(c *BackupCommand) { c.Vault = "" },
		func(c *BackupCommand) { c.Target = target },
		func(c *BackupCommand) { c.Target = strings.Repeat("a", 64) },
		func(c *BackupCommand) { c.Sources = c.Vault },
		func(c *BackupCommand) { c.Vault = strings.Repeat("1", 64) },
		func(c *BackupCommand) { c.ExpectedRevision = 0 },
		func(c *BackupCommand) { c.ExpectedIdentity = strings.Repeat("b", 64) },
	} {
		invalid := c
		change(&invalid)
		if j, err := a.SubmitBackup(ctx, invalid); err == nil || j.ID != "" {
			t.Fatal("错误选择获得签收")
		}
	}
	if j, err := a.SubmitBackup(ctx, BackupCommand{Decision: c.Decision, Vault: p.Vault.ID}); err == nil || j.ID != "" {
		t.Fatal("目标缺失时自动选择")
	}
	req, closePage := context.WithCancel(ctx)
	j, err := a.SubmitBackup(req, c)
	closePage()
	if err != nil || len(j.ID) != 65 || j.ID[0] != 'B' || j.State != "queued" || j.Revision != 1 || j.Grant == "" || j.Target != p.Target.ID || j.Created.IsZero() || j.Summary != nil || !j.Vault || j.Sources || !j.Attachments || !j.History {
		t.Fatal("单次签收不完整", err)
	}
	if names, err := os.ReadDir(target); err != nil || len(names) > 0 {
		t.Fatal("签收前后直接写入备份目录", err)
	}
	again, err := a.SubmitBackup(ctx, c)
	if err != nil || !reflect.DeepEqual(again, j) {
		t.Fatal("同键重交不一致", err)
	}
	other := c
	other.Attachments = false
	if _, err := a.SubmitBackup(ctx, other); !errors.Is(err, ErrConflict) {
		t.Fatal("同键换范围", err)
	}
	other.Decision = decide(t, a, "4")
	if _, err := a.SubmitBackup(ctx, other); !errors.Is(err, ErrBackingUp) {
		t.Fatal("两个签收争抢同一执行机会", err)
	}
	current := panelForTest(t, a)
	if len(current.Jobs) != 1 || !reflect.DeepEqual(current.Jobs[0], j) {
		t.Fatal("关页丢签收")
	}
	b, err := json.Marshal(current)
	if err != nil || bytes.Contains(b, []byte(c.RequestKey)) || bytes.Contains(b, []byte(data)) || bytes.Contains(b, []byte("requestKey")) {
		t.Fatal("回执含私有字段", err)
	}
	if _, err := a.Revoke(ctx, RevokeCommand{Decision: decide(t, a, "5"), Grant: j.Grant}); err != nil {
		t.Fatal("备份挡住撤权", err)
	}
	if pending := panelForTest(t, a).Jobs[0]; !pending.Stopping || pending.State != "queued" {
		t.Fatal("许可已失效仍显示可撤销")
	}
	if a.ConfirmDelivery(ctx, current) == nil {
		t.Fatal("撤销后还能交付过期范围")
	}
}

func TestBackupRequiresExplicitDestination(t *testing.T) {
	a := openBackupApp(t, t.TempDir(), t.TempDir(), "")
	defer closeApp(t, a)
	defer a.Stop()
	if p := panelForTest(t, a); p.Target != (Directory{}) {
		t.Fatal("没有目标时默认选择了目录")
	}
	c := chooseBackup(t, a, "1", "2")
	c.Target = strings.Repeat("b", 64)
	if j, err := a.SubmitBackup(t.Context(), c); err == nil || j.ID != "" {
		t.Fatal("可以虚构未指定的目标")
	}
}

func TestBackupNeverRecreatesMissingOrDamagedReceipt(t *testing.T) {
	for _, mode := range []string{"missing", "wrong state", "other scope"} {
		t.Run(mode, func(t *testing.T) {
			data, vault, target := t.TempDir(), t.TempDir(), t.TempDir()
			a := openBackupApp(t, data, vault, target)
			defer func() { a.Stop(); closeApp(t, a) }()
			c := chooseBackup(t, a, "1", "2")
			j, err := a.SubmitBackup(t.Context(), c)
			if err != nil {
				t.Fatal(err)
			}
			r, _, err := a.readBackup(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "missing" {
				if err := os.Rename(filepath.Join(data, "private", "backups", j.ID), filepath.Join(t.TempDir(), "旧回执")); err != nil {
					t.Fatal(err)
				}
			} else {
				r.Cutoff = r.Created
				r.State = "preparing"
				if mode == "wrong state" {
					r.State = "verified"
				} else {
					r.Scope.Vault = strings.Repeat("b", 64)
				}
				b, err := json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := a.data.SaveSnapshot("backups", j.ID, 1, b); err != nil {
					t.Fatal(err)
				}
			}
			a.Stop()
			closeApp(t, a)
			a = openBackupApp(t, data, vault, target)
			if again, err := a.SubmitBackup(t.Context(), c); err == nil || again.ID != "" {
				t.Fatal("旧批准重新生成缺失回执")
			}
			p := panelForTest(t, a)
			if len(p.Jobs) > 0 || mode != "missing" && p.Isolated != 1 {
				t.Fatal("可疑记录被当作成功")
			}
		})
	}
}

func TestFirstBackupSaveUncertainStopsNewBackups(t *testing.T) {
	data, vault, target := t.TempDir(), t.TempDir(), t.TempDir()
	a := openBackupApp(t, data, vault, target)
	defer closeApp(t, a)
	defer a.Stop()
	c := chooseBackup(t, a, "1", "2")
	j := backupOnce(t, a, c)
	r, _, err := a.readBackup(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	// 用已可见的第一代造成写入冲突，模拟发布后同步或关闭报错时的同一现场。
	a.mu.Lock()
	a.backup = ""
	_, err = a.queueBackupLocked(r)
	a.mu.Unlock()
	if !errors.Is(err, ErrStorage) {
		t.Fatal("没有触发首代落盘失败", err)
	}
	if _, err := a.SubmitBackup(t.Context(), c); !errors.Is(err, ErrStorage) {
		t.Fatal("把无法领取的旧任务交成排队", err)
	}
	if _, err := a.Backups(t.Context()); !errors.Is(err, ErrStorage) {
		t.Fatal("尚未重启就当作可用", err)
	}
	if entries, err := os.ReadDir(target); err != nil || len(entries) != 0 {
		t.Fatal("触碰备份目标")
	}
}

func TestBackupRecordBoundToPermission(t *testing.T) {
	a := openBackupApp(t, t.TempDir(), t.TempDir(), t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	c := chooseBackup(t, a, "1", "2")
	j := backupOnce(t, a, c)
	r, _, err := a.readBackup(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	r.Grant = panelForTest(t, a).Vault.Grant
	if r.valid(j.ID, j.Revision) {
		t.Fatal("持久签收接受了别的许可编号")
	}
}
