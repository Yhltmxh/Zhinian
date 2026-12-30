package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func backupOnce(t *testing.T, a *App, c BackupCommand) BackupJob {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	j, err := a.SubmitBackup(ctx, c)
	cancel()
	if err != nil || j.State != "queued" {
		t.Fatal("备份未获签收", err)
	}
	return j
}

func checkBackupNow(t *testing.T, a *App, id, state string) BackupJob {
	t.Helper()
	synctest.Wait()
	p := panelForTest(t, a)
	for _, j := range p.Jobs {
		if j.ID == id {
			if j.State != state {
				t.Fatalf("期望状态 %s，实际 %s %s", state, j.State, j.Reason)
			}
			return j
		}
	}
	t.Fatal("任务已丢失")
	return BackupJob{}
}

func TestStopResumesTrialButNotQueuedBackup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		data, vault, target := t.TempDir(), t.TempDir(), t.TempDir()
		slow, backup := func() (Job, BackupJob) {
			a := openBackupApp(t, data, vault, target)
			defer closeApp(t, a)
			finish := runWorker(t, a)
			defer finish()
			slow := submitDemo(t, a, demoKey, true)
			jobNow(t, a, slow.ID, "running")
			queued := backupOnce(t, a, chooseBackup(t, a, "1", "2"))
			checkBackupNow(t, a, queued.ID, "queued")
			if err := a.RequestStop(t.Context()); err != nil {
				t.Fatal(err)
			}
			return slow, queued
		}()
		var revision uint64
		for range 2 {
			func() {
				a := openBackupApp(t, data, vault, target)
				defer closeApp(t, a)
				finish := runWorker(t, a)
				defer finish()
				// 虚拟时间越过三个慢速项和下一轮后台扫描。
				time.Sleep(25 * time.Second)
				jobNow(t, a, slow.ID, "completed")
				j := checkBackupNow(t, a, backup.ID, "failed")
				if j.Reason != "interrupted" || j.Grant != "" || (revision != 0 && revision != j.Revision) {
					t.Fatal("中断后的备份回执或单次许可有误")
				}
				revision = j.Revision
				if files, err := os.ReadDir(target); err != nil || len(files) != 0 {
					t.Fatal("重启后重新复制了手动备份")
				}
			}()
		}
	})
}

func TestManualBackupWorkerRunsBetweenItems(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		data, vault, target := t.TempDir(), t.TempDir(), t.TempDir()
		if err := os.WriteFile(filepath.Join(vault, "指引.md"), []byte("正文"), 0600); err != nil {
			t.Fatal(err)
		}
		a := openBackupApp(t, data, vault, target)
		defer closeApp(t, a)
		stop := runWorker(t, a)
		defer stop()
		ctx := t.Context()
		slow := submitDemo(t, a, demoKey, true)
		jobNow(t, a, slow.ID, "running")
		c := chooseBackup(t, a, "1", "2")
		j := backupOnce(t, a, c)
		checkBackupNow(t, a, j.ID, "queued")
		if _, err := a.Submit(ctx, DemoCommand{RequestKey: secondKey}); !errors.Is(err, ErrBackingUp) {
			t.Fatal("备份接单后允许新任务写入", err)
		}
		if _, err := a.Cancel(ctx, slow.ID, CancelCommand{RequestKey: secondKey, ExpectedRevision: 2, All: true}); !errors.Is(err, ErrBackingUp) {
			t.Fatal("导出任务中途改了进度", err)
		}
		if _, err := a.ScanDirectory(ctx, ScanCommand{Kind: "vault", ID: c.Vault, Grant: panelForTest(t, a).Vault.Grant}); !errors.Is(err, ErrBackingUp) {
			t.Fatal("仍能从扫描更新保护记录", err)
		}
		time.Sleep(3 * time.Second)
		done := checkBackupNow(t, a, j.ID, "verified")
		if done.Revision != 5 || done.Digest == "" || done.Size == 0 || done.Summary == nil || done.Summary.Vault != 1 || done.Summary.Records < 2 || done.Cutoff.IsZero() || done.Grant != "" || done.Review {
			t.Fatal("发布校验回执不全")
		}
		if current := jobNow(t, a, slow.ID, "running"); current.Items[0].Outcome != "done" || current.Items[1].Outcome != "pending" {
			t.Fatal("没有停在安全点")
		}
		zipName := filepath.Join(target, "ZhinianBackups", j.ID+".zip")
		raw, err := os.ReadFile(zipName)
		if err != nil || int64(len(raw)) != done.Size || checksum(raw) != done.Digest {
			t.Fatal("成品与回执不符", err)
		}
		files := readBackupPackage(t, raw)
		if string(files["vault/指引.md"]) != "正文" || !strings.Contains(string(files["records/tasks/"+slow.ID+".json"]), `"outcome":"done"`) {
			t.Fatal("副本没有包含截止点真实进度")
		}
		if existing, err := a.SubmitBackup(ctx, c); err != nil || existing.Digest != done.Digest || existing.State != "verified" {
			t.Fatal("原键重交又启动了任务", err)
		}
		time.Sleep(6 * time.Second)
		jobNow(t, a, slow.ID, "completed")
		c = chooseBackup(t, a, "3", "4")
		next := backupOnce(t, a, c)
		checkBackupNow(t, a, next.ID, "verified")
		if before, err := os.ReadFile(zipName); err != nil || checksum(before) != done.Digest {
			t.Fatal("下一份改变了上一份成品", err)
		}
	})
}

func TestBackupWithdrawnBeforeCopyDoesNotCreateFiles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		target := t.TempDir()
		a := openBackupApp(t, t.TempDir(), t.TempDir(), target)
		defer closeApp(t, a)
		c := chooseBackup(t, a, "1", "2")
		j := backupOnce(t, a, c)
		if _, err := a.Revoke(t.Context(), RevokeCommand{Decision: decide(t, a, "3"), Grant: j.Grant}); err != nil {
			t.Fatal(err)
		}
		stop := runWorker(t, a)
		defer stop()
		done := checkBackupNow(t, a, j.ID, "failed")
		if done.Reason != "withdrawn" || done.Review || done.Summary != nil || done.Digest != "" {
			t.Fatal("撤权状态错误")
		}
		if entries, err := os.ReadDir(target); err != nil || len(entries) != 0 {
			t.Fatal("撤销后仍触碰目标")
		}
		other := submitDemo(t, a, demoKey, false)
		jobNow(t, a, other.ID, "completed")
	})
}

func TestBackupDoesNotUseNewDestinationAtRestart(t *testing.T) {
	data, vault, oldTarget, newTarget := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	a := openBackupApp(t, data, vault, oldTarget)
	c := chooseBackup(t, a, "1", "2")
	j := backupOnce(t, a, c)
	a.Stop()
	closeApp(t, a)
	synctest.Test(t, func(t *testing.T) {
		a := openBackupApp(t, data, vault, newTarget)
		defer closeApp(t, a)
		stop := runWorker(t, a)
		defer stop()
		done := checkBackupNow(t, a, j.ID, "failed")
		if done.Reason != "interrupted" || done.Target == panelForTest(t, a).Target.ID || done.Grant != "" {
			t.Fatal("采用新位置续办旧授权")
		}
		for _, dir := range []string{oldTarget, newTarget} {
			if entries, err := os.ReadDir(dir); err != nil || len(entries) > 0 {
				t.Fatal("重启后重发备份", err)
			}
		}
	})
}

func TestBackupPausesForActiveDirectoryCheck(t *testing.T) {
	a := openBackupApp(t, t.TempDir(), t.TempDir(), t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	c := chooseBackup(t, a, "1", "2")
	_, finish, err := a.startScan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.SubmitBackup(t.Context(), c); !errors.Is(err, ErrScanning) {
		t.Fatal("未等待扫描记录落稳", err)
	}
	finish()
	backupOnce(t, a, c)
}

func TestDamagedBackupEntryDoesNotBlockOtherTasks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		data := t.TempDir()
		a := openBackupApp(t, data, t.TempDir(), t.TempDir())
		defer closeApp(t, a)
		j := submitDemo(t, a, demoKey, false)
		c := chooseBackup(t, a, "1", "2")
		for _, name := range []string{"异常目录", "B.invalid", "b" + strings.Repeat("f", 64)} {
			if err := os.MkdirAll(filepath.Join(data, "private", "backups", name), 0700); err != nil {
				t.Fatal(err)
			}
		}
		active := backupOnce(t, a, c)
		stop := runWorker(t, a)
		defer stop()
		jobNow(t, a, j.ID, "completed")
		checkBackupNow(t, a, active.ID, "verified")
		if p := panelForTest(t, a); p.Isolated != 3 {
			t.Fatal("未逐项报告异常", p.Isolated)
		}
	})
}

func TestBackupBlocksNewApprovalsButNotReadingOrRevoke(t *testing.T) {
	ctx := t.Context()
	a := openBackupApp(t, t.TempDir(), t.TempDir(), t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	p := preview(t, a, "1")
	runOneJob(t, a, admit(t, a, selectionCommand(t, a, p, "2", 0)))
	c := chooseBackup(t, a, "3", "4")
	j := backupOnce(t, a, c)
	listing, err := a.Archives(ctx)
	if err != nil || len(listing.Rows) != 1 {
		t.Fatal("备份妨碍清单查询", err)
	}
	d := decide(t, a, "5")
	if _, err := a.PreviewExamples(ctx, d); !errors.Is(err, ErrBackingUp) {
		t.Error("新预检使在途备份失效", err)
	}
	if _, err := a.AllowDirectory(ctx, DirectoryCommand{Decision: d, Kind: "vault", ID: c.Vault}); !errors.Is(err, ErrBackingUp) {
		t.Error("修改目录授权", err)
	}
	if _, err := a.AllowRead(ctx, ReadCommand{Decision: d, Selected: []string{listing.Rows[0].ID}}); !errors.Is(err, ErrBackingUp) {
		t.Error("修改归档读权", err)
	}
	if _, err := a.PrepareUpload(ctx, UploadCommand{Decision: d, Collection: 1}); !errors.Is(err, ErrBackingUp) {
		t.Error("发起新的接收", err)
	}
	if current := decide(t, a, "5"); current != d {
		t.Fatal("有命令擅自更改了修订")
	}
	if _, err := a.Revoke(ctx, RevokeCommand{Decision: d, Grant: j.Grant}); err != nil {
		t.Fatal("阻止撤权", err)
	}
}

func TestBackupFailureReportsCancellationBeforeReadError(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	err := errors.Join(ErrDirectory, context.Canceled)
	if backupFailure(ctx, err) != "withdrawn" {
		t.Fatal("读取中撤权被当成外改")
	}
	cancel()
	if backupFailure(ctx, err) != "interrupted" {
		t.Fatal("读取中停服被当成外改")
	}
}

func TestBackupStorageFailureDoesNotStopArchiveWorker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		data := t.TempDir()
		a := openBackupApp(t, data, t.TempDir(), t.TempDir())
		defer closeApp(t, a)
		demo := submitDemo(t, a, demoKey, false)
		if err := os.WriteFile(filepath.Join(data, "private", "backups"), []byte("异常条目"), 0600); err != nil {
			t.Fatal(err)
		}
		stop := runWorker(t, a)
		defer stop()
		jobNow(t, a, demo.ID, "completed")
		if _, err := a.Backups(t.Context()); !errors.Is(err, ErrStorage) {
			t.Fatal("未报告备份区域不可用", err)
		}
	})
}
