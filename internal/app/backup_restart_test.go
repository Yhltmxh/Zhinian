package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// 只在测试进程停于真实写入边界，生产执行路径没有专用故障开关。
type backupStopPoint struct {
	context.Context
	check func()
}

func (p backupStopPoint) Err() error { p.check(); return p.Context.Err() }

func waitForBackupKill(t *testing.T, base, step string) {
	t.Helper()
	a := openBackupApp(t, filepath.Join(base, "data"), filepath.Join(base, "vault"), filepath.Join(base, "target"))
	j := backupOnce(t, a, chooseBackup(t, a, "1", "2"))
	r, _, err := a.readBackup(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	stop := func() {
		fmt.Println(j.ID)
		if _, err := io.ReadFull(os.Stdin, make([]byte, 1)); err != nil {
			t.Fatal(err)
		}
	}
	if step == "signed" {
		stop()
	}
	b := backupRun{app: a, record: r, rev: 1}
	ctx, done, err := a.policy.BeginBackup(t.Context(), r.permit())
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	point := backupStopPoint{ctx, func() {
		switch step {
		case "registered":
			if b.rev == 3 && b.file.Stamp().Size == 0 {
				stop()
			}
		case "partial":
			if b.rev == 3 && b.file.Stamp().Size > 0 {
				stop()
			}
		case "sealed":
			if b.rev == 4 {
				stop()
			}
		}
	}}
	if err := b.copy(point); err != nil {
		t.Fatal(err)
	}
	if step == "published" || step == "damaged" || step == "moved" {
		stop()
	}
	t.Fatal("未经过指定交接点")
}

func TestKillAtBackupBoundary(t *testing.T) {
	if base := os.Getenv("ZHINIAN_SYNTHETIC_BACKUP"); base != "" {
		waitForBackupKill(t, base, os.Getenv("ZHINIAN_BACKUP_STEP"))
		return
	}
	for _, step := range []string{"signed", "registered", "partial", "sealed", "published", "damaged", "moved"} {
		t.Run(step, func(t *testing.T) {
			base, cache := t.TempDir(), t.TempDir()
			data, vault, target := filepath.Join(base, "data"), filepath.Join(base, "vault"), filepath.Join(base, "target")
			for _, name := range []string{vault, target} {
				if err := os.Mkdir(name, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(vault, "合成.png"), make([]byte, 2<<20), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(vault, "第二项.md"), []byte("合成文本"), 0600); err != nil {
				t.Fatal(err)
			}
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, exe, "-test.run=^TestKillAtBackupBoundary$")
			child.Env = []string{"ZHINIAN_SYNTHETIC_BACKUP=" + base, "ZHINIAN_BACKUP_STEP=" + step,
				"TEMP=" + cache, "TMP=" + cache, "TMPDIR=" + cache, "LOCALAPPDATA=" + cache}
			if _, err := child.StdinPipe(); err != nil {
				t.Fatal(err)
			}
			output, err := child.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if child.ProcessState == nil {
					_ = child.Process.Kill()
					_ = child.Wait()
				}
			}()
			ready := bufio.NewScanner(output)
			if !ready.Scan() || len(ready.Text()) != 65 || !strings.HasPrefix(ready.Text(), "B") {
				t.Fatal("没有到达备份中断位置")
			}
			id := ready.Text()
			if err := child.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			if err := child.Wait(); err == nil {
				t.Fatal("未实际强停子进程")
			}
			dir := filepath.Join(target, "ZhinianBackups")
			part, final := filepath.Join(dir, "."+id+".part"), filepath.Join(dir, id+".zip")
			if step == "moved" {
				if err := os.Rename(final, filepath.Join(t.TempDir(), "移走.zip")); err != nil {
					t.Fatal(err)
				}
			}
			if step == "damaged" {
				if err := os.WriteFile(final, []byte("外部改动"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if step == "partial" {
				if f, err := os.Stat(part); err != nil || f.Size() == 0 {
					t.Fatal("没有实际写入", err)
				}
			}
			var previous BackupJob
			for attempt := range 2 {
				a := openBackupApp(t, data, vault, target)
				if err := a.recoverBackups(ctx); err != nil {
					t.Fatal(err)
				}
				p := panelForTest(t, a)
				if len(p.Jobs) != 1 || p.Isolated != 0 || p.Jobs[0].ID != id {
					t.Fatal("强停后未能核对同一任务")
				}
				job := p.Jobs[0]
				if attempt > 0 && (previous.Revision != job.Revision || previous.Digest != job.Digest) {
					t.Fatal("重复恢复推进了旧任务")
				}
				previous = job
				if step == "published" {
					raw, err := os.ReadFile(final)
					if err != nil || job.State != "verified" || job.Digest != checksum(raw) || job.Summary == nil || job.Summary.Vault != 2 {
						t.Fatal("没有补回原成品的回执", err)
					}
				} else {
					if job.State != "failed" || job.Grant != "" || job.Review != (step == "partial" || step == "damaged" || step == "moved") || job.Summary != nil {
						t.Fatal("不确定副本误报成功或缺少复核提示", job.State, job.Reason, job.Review)
					}
					if step == "damaged" {
						if data, err := os.ReadFile(final); err != nil || string(data) != "外部改动" {
							t.Fatal("替换损坏的成品")
						}
					} else if _, err := os.Stat(final); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("强停后擅自继续发布")
					}
				}
				if _, err := os.Stat(part); (step == "partial" && err != nil) || (step != "partial" && !errors.Is(err, os.ErrNotExist)) {
					t.Fatal("遗留暂存核对错误", err)
				}
				// 强停产生的真实待办可由原回执核对。第二次启动仍不能重做或把失败改成成功。
				if job.Review {
					if job.Reviewed != (attempt > 0) || len(currentMessages(t, a).Todos) != 1-attempt {
						t.Fatal("强停后错误隐藏待办或重复提醒")
					}
					if err := a.ReviewBackup(ctx, reviewDecision(t, a, job)); err != nil {
						t.Fatal("未记录人工核对", err)
					}
				} else {
					c := reviewDecision(t, a, job)
					c.Report = strings.Repeat("a", 64)
					if !errors.Is(a.ReviewBackup(ctx, c), ErrConflict) {
						t.Fatal("无需核对的回执接受了确认")
					}
				}
				a.Stop()
				closeApp(t, a)
			}
		})
	}
}

func linkBackupDir(t *testing.T, base, child string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", "selected", child)
		cmd.Dir = base
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := os.Symlink(child, filepath.Join(base, "selected")); err != nil {
		t.Fatal(err)
	}
}

func TestBackupChangesDuringCopy(t *testing.T) {
	for _, change := range []string{"revoke", "read", "edited", "target", "occupied"} {
		t.Run(change, func(t *testing.T) {
			ctx := t.Context()
			data, vault, base := t.TempDir(), t.TempDir(), t.TempDir()
			for _, name := range []string{"first", "second"} {
				if err := os.Mkdir(filepath.Join(base, name), 0700); err != nil {
					t.Fatal(err)
				}
			}
			linkBackupDir(t, base, "first")
			selected := filepath.Join(base, "selected")
			name := filepath.Join(vault, "A.md")
			if err := os.WriteFile(name, []byte(strings.Repeat("a", 2<<20)), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("合成文本"), 0600); err != nil {
				t.Fatal(err)
			}
			a := openBackupApp(t, data, vault, selected)
			defer closeApp(t, a)
			defer a.Stop()
			previous := backupOnce(t, a, chooseBackup(t, a, "1", "2"))
			if err := a.runBackup(ctx); err != nil {
				t.Fatal(err)
			}
			_, done, err := a.readBackup(previous.ID)
			if err != nil || done.State != "verified" {
				t.Fatal("没有有效上一份", err)
			}
			j := backupOnce(t, a, chooseBackup(t, a, "3", "4"))
			r, _, err := a.readBackup(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			b := backupRun{app: a, record: r, rev: 1}
			scan, finish, err := a.policy.BeginBackup(ctx, r.permit())
			if err != nil {
				t.Fatal(err)
			}
			defer finish()
			dir := filepath.Join(base, "first", "ZhinianBackups")
			final := filepath.Join(dir, j.ID+".zip")
			changed := false
			cancel := RevokeCommand{Decision: decide(t, a, "5"), Grant: j.Grant}
			if change == "read" {
				cancel.Grant = panelForTest(t, a).Vault.Grant
			}
			check := backupStopPoint{scan, func() {
				if changed || b.rev != 3 || b.file.Stamp().Size == 0 {
					return
				}
				// 只在已写入部分字节且未持任何授权或任务锁时触发，验证慢复制可撤销。
				if !a.mu.TryLock() {
					return
				}
				a.mu.Unlock()
				if !a.data.CommitLock().TryLock() {
					return
				}
				a.data.CommitLock().Unlock()
				changed = true
				switch change {
				case "revoke", "read":
					if _, err := a.Revoke(ctx, cancel); err != nil {
						t.Fatal(err)
					}
				case "edited":
					if err := os.WriteFile(name, []byte("外部修改"), 0600); err != nil {
						t.Fatal(err)
					}
				case "target":
					if err := os.Rename(selected, filepath.Join(base, "former")); err != nil {
						t.Fatal(err)
					}
					linkBackupDir(t, base, "second")
				case "occupied":
					if err := os.WriteFile(final, []byte("占位原件"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}}
			cause := b.copy(check)
			if !changed || cause == nil {
				t.Fatal("复制途中变化未生效")
			}
			if err := b.settle(ctx, cause); err != nil {
				t.Fatal(err)
			}
			_, failed, err := a.readBackup(j.ID)
			if err != nil || failed.State != "failed" || failed.Summary != nil || failed.Review != (change == "target" || change == "occupied") {
				t.Fatal("失败状态或清理提示错误", err, failed.Reason, failed.Review)
			}
			if (change == "revoke" || change == "read") && failed.Reason != "withdrawn" {
				t.Fatal("未标明撤权", failed.Reason)
			}
			if raw, err := os.ReadFile(filepath.Join(dir, previous.ID+".zip")); err != nil || checksum(raw) != done.Digest {
				t.Fatal("改变了已有成品", err)
			}
			if content, err := os.ReadFile(final); change == "occupied" {
				if err != nil || string(content) != "占位原件" {
					t.Fatal("覆盖占位文件", err)
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				t.Fatal("意外发布", err)
			}
			if list, err := os.ReadDir(filepath.Join(base, "second")); err != nil || len(list) > 0 {
				t.Fatal("错写替代目标", err)
			}
			if _, err := os.Stat(filepath.Join(dir, "."+j.ID+".part")); change != "target" && !errors.Is(err, os.ErrNotExist) {
				t.Fatal("本次可清理暂存仍在", err)
			}
		})
	}
}
