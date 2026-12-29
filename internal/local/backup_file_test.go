package local

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func targetForTest(t *testing.T, root string) *BackupTarget {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	d, err := OpenWorkspaceWithBackup(t.TempDir(), "", "", root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Error(err)
		}
	})
	dest, err := d.BackupDestination()
	if err != nil {
		t.Fatal(err)
	}
	return dest
}

func stageSample(t *testing.T, b *BackupTarget, id string) *BackupFile {
	t.Helper()
	f, err := b.StageBackup(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	})
	p := f.Stamp()
	if p.Operation != id || p.Target != b.Identity() || len(p.Area) != 64 || len(p.File) != 64 || p.Digest != "" {
		t.Fatal("暂存还没有独立身份")
	}
	if n, err := io.WriteString(f, "合成的副本"); err != nil || n != len("合成的副本") {
		t.Fatal(err)
	}
	return f
}

func TestBackupPublication(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	b := targetForTest(t, root)
	id := "B" + strings.Repeat("1", 64)
	for _, bad := range []string{"", "../" + id, "B1", "B" + strings.Repeat("G", 64)} {
		if f, err := b.StageBackup(ctx, bad); err == nil || f != nil {
			t.Fatal("接受了任意路径")
		}
	}
	f := stageSample(t, b, id)
	if b.VerifyBackup(ctx, f.Stamp()) == nil || f.Publish(ctx) == nil {
		t.Fatal("未校验也能发布或验成")
	}
	if d, err := b.StageBackup(ctx, id); err == nil || d != nil {
		t.Fatal("重复准备覆盖同名文件")
	}
	reader, err := f.Seal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stamp := f.Stamp()
	if stamp.Digest != digest([]byte("合成的副本")) || stamp.Size != int64(len("合成的副本")) {
		t.Fatal("未核对最终内容")
	}
	data, err := io.ReadAll(io.NewSectionReader(reader, 0, stamp.Size))
	if err != nil || string(data) != "合成的副本" {
		t.Fatal("无法复核暂存内容", err)
	}
	if _, err := f.Write([]byte("改动")); err == nil {
		t.Fatal("校验后可以追加")
	}
	if err := f.Publish(ctx); err != nil {
		t.Fatal(err)
	}
	if f.Publish(ctx) == nil {
		t.Fatal("重复使用一次性文件")
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := b.VerifyBackup(ctx, stamp); err != nil {
		t.Fatal(err)
	}
	if removed, err := b.DiscardBackup(stamp); err != nil || removed {
		t.Fatal(err)
	}
	if d, err := b.StageBackup(ctx, id); err == nil || d != nil {
		t.Fatal("同名成品已存在仍准备")
	}
	name := filepath.Join(root, "ZhinianBackups", id+".zip")
	if err := os.WriteFile(name, []byte("相同长度错"), 0600); err != nil {
		t.Fatal(err)
	}
	if b.VerifyBackup(ctx, stamp) == nil {
		t.Fatal("改过内容仍通过校验")
	}
}

func TestBackupStopOrConflictKeepsAllOtherFiles(t *testing.T) {
	for _, reason := range []string{"cancel", "tamper", "occupied", "other-temp"} {
		t.Run(reason, func(t *testing.T) {
			root := t.TempDir()
			b := targetForTest(t, root)
			ctx := t.Context()
			id := "B" + strings.Repeat("a", 64)
			dir := filepath.Join(root, "ZhinianBackups")
			temp := filepath.Join(dir, "."+id+".part")
			final := filepath.Join(dir, id+".zip")
			f := stageSample(t, b, id)
			previous := filepath.Join(dir, "旧版.zip")
			write := func(name string) {
				t.Helper()
				if err := os.WriteFile(name, []byte("保留"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			keep := func(name string) {
				t.Helper()
				if got, err := os.ReadFile(name); err != nil || string(got) != "保留" {
					t.Fatal("改动了别的文件", err)
				}
			}
			write(previous)
			if reason == "tamper" {
				f.writer = afterBackupClose{f.writer, func() { write(temp) }}
				if _, err := f.Seal(ctx); err == nil {
					t.Fatal("暂存外改未被发现")
				}
			} else if _, err := f.Seal(ctx); err != nil {
				t.Fatal(err)
			}
			stamp := f.Stamp()
			if reason == "cancel" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			if reason == "other-temp" {
				if err := os.Rename(temp, temp+"-moved"); err != nil {
					if !rejectedBackupMove(err) {
						t.Fatal(err)
					}
					if err := f.Close(); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(temp, temp+"-moved"); err != nil {
						t.Fatal(err)
					}
				}
				write(temp)
			}
			if reason == "occupied" {
				write(final)
			}
			if f.Publish(ctx) == nil {
				t.Fatal("异常仍发布")
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			_, err := b.DiscardBackup(stamp)
			if reason == "tamper" || reason == "other-temp" {
				if err == nil {
					t.Fatal("未报告异常暂存")
				}
				keep(temp)
			} else if err != nil {
				t.Fatal(err)
			} else if _, err := os.Stat(temp); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("本次暂存未清理")
			}
			if reason == "occupied" {
				keep(final)
			} else if _, err := os.Stat(final); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("意外产生正式文件")
			}
			keep(previous)
		})
	}
}

type backupFault struct {
	syncWriter
	step  string
	fault error
}

func (w backupFault) Write(b []byte) (int, error) {
	if w.step == "write" || w.step == "short" {
		n, err := w.syncWriter.Write(b[:len(b)/2])
		if w.step == "write" {
			err = errors.Join(err, w.fault)
		}
		return n, err
	}
	return w.syncWriter.Write(b)
}

func (w backupFault) Sync() error {
	if w.step == "sync" {
		return w.fault
	}
	return w.syncWriter.Sync()
}

func (w backupFault) Close() error {
	err := w.syncWriter.Close()
	if w.step == "close" {
		err = errors.Join(err, w.fault)
	}
	return err
}

func TestBackupFailureCannotBeSealedOrPublished(t *testing.T) {
	for _, step := range []string{"short", "write", "sync", "close", "cancel", "limit"} {
		t.Run(step, func(t *testing.T) {
			b := targetForTest(t, t.TempDir())
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f, err := b.StageBackup(ctx, "B"+strings.Repeat("2", 64))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			fault := errors.New("模拟无可用空间")
			f.writer = backupFault{f.writer, step, fault}
			if step == "cancel" {
				cancel()
			}
			if step == "limit" {
				f.stamp.Size = backupLimit
			}
			_, writeErr := io.WriteString(f, "回执不得生成")
			if step == "short" && !errors.Is(writeErr, io.ErrShortWrite) {
				t.Fatal(writeErr)
			}
			if step == "write" && !errors.Is(writeErr, fault) {
				t.Fatal(writeErr)
			}
			if step == "cancel" && !errors.Is(writeErr, context.Canceled) {
				t.Fatal(writeErr)
			}
			if step == "limit" {
				f.stamp.Size = 0
				if !errors.Is(writeErr, ErrBackupLimit) {
					t.Fatal("超限还允许写")
				}
			}
			if writeErr != nil {
				if _, err := io.WriteString(f, "继续"); err == nil {
					t.Fatal("写失败后又接受新内容")
				}
			}
			if _, err := f.Seal(t.Context()); err == nil || f.Publish(t.Context()) == nil {
				t.Fatal("失败仍发布")
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := b.DiscardBackup(f.Stamp()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestInterruptedBackupNeverDiscardsUnverifiedBytes(t *testing.T) {
	b := targetForTest(t, t.TempDir())
	id := "B" + strings.Repeat("3", 64)
	f, err := b.StageBackup(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	before := f.Stamp()
	if _, err := io.WriteString(f, "未保存新回执"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.DiscardBackup(before); err == nil {
		t.Fatal("只凭旧回执清理了非空文件")
	}
	for _, wrong := range []*string{&before.File, &before.Area, &before.Target, &before.Operation, &before.Digest} {
		before = f.Stamp()
		*wrong = strings.Repeat("0", len(*wrong))
		if _, err := b.DiscardBackup(before); err == nil {
			t.Fatal("使用身份不符的回执清理")
		}
	}
	for n := range 2 {
		if removed, err := b.DiscardBackup(f.Stamp()); err != nil || removed != (n == 0) {
			t.Fatal(err)
		}
	}
}

func TestBackupDoesNotFollowMovedOutput(t *testing.T) {
	for _, mode := range []string{"moved", "linked", "area"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			b := targetForTest(t, root)
			f := stageSample(t, b, "B"+strings.Repeat("d", 64))
			dir := filepath.Join(root, backupArea)
			name := filepath.Join(dir, f.Stamp().temporary())
			other := filepath.Join(t.TempDir(), "别处")
			var err error
			switch mode {
			case "moved":
				err = os.Rename(name, other)
			case "linked":
				err = os.Link(name, other)
			case "area":
				err = os.Rename(dir, other)
				other = filepath.Join(other, f.Stamp().temporary())
			}
			if err != nil {
				if !rejectedBackupMove(err) {
					t.Fatal(err)
				}
				return
			}
			if n, err := io.WriteString(f, "不应写入"); n != 0 || err == nil {
				t.Fatal("继续写到批准范围之外")
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(other)
			if err != nil || string(data) != "合成的副本" {
				t.Fatal("外部文件发生变化", err)
			}
		})
	}
}

type afterBackupClose struct {
	syncWriter
	action func()
}

func (w afterBackupClose) Close() error {
	err := w.syncWriter.Close()
	w.action()
	return err
}

func TestBackupCopiesShareSingleAttempt(t *testing.T) {
	b := targetForTest(t, t.TempDir())
	f := stageSample(t, b, "B"+strings.Repeat("e", 64))
	if _, err := f.Seal(t.Context()); err != nil {
		t.Fatal(err)
	}
	another := *f
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(f.Publish(ctx), context.Canceled) {
		t.Fatal("未取消")
	}
	if another.Publish(t.Context()) == nil {
		t.Fatal("复制对象后仍能使用已消费的操作")
	}
	if err := another.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.DiscardBackup(f.Stamp()); err != nil {
		t.Fatal(err)
	}
}
