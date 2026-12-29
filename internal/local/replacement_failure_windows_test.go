package local

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// 只替换实际临时文件的写或同步结果，不填满系统磁盘。复用写入、关闭、重开与恢复路径。
type failedStageWriter struct {
	*os.File
	atSync bool
	cause  error
}

// Write 模拟写到一半才发现失败，或留到同步时失败。
func (w failedStageWriter) Write(b []byte) (int, error) {
	if w.atSync {
		return w.File.Write(b)
	}
	n, err := w.File.Write(b[:len(b)/2])
	return n, errors.Join(err, w.cause)
}

// Sync 保留已写字节并报告无法确认落盘。
func (w failedStageWriter) Sync() error {
	return w.cause
}

func interruptWrite(t *testing.T, v *Vault, w Replacement, cause error, atSync bool) {
	t.Helper()
	s, err := v.noteSite(w.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := s.close(); err != nil {
			t.Error(err)
		}
	}()
	r, err := s.remember(t.Context(), w, []byte(revisedNote))
	if err != nil {
		t.Fatal(err)
	}
	if err := v.dir.data.saveReplacement(r, 0); err != nil {
		t.Fatal(err)
	}
	tmp, err := s.work.OpenFile("pending", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	writer := failedStageWriter{tmp, atSync, cause}
	if err := writeAndClose(writer, []byte(revisedNote)); !errors.Is(err, cause) {
		t.Fatal("写入错误未上报", err)
	}
	if err := tmp.Close(); !errors.Is(err, os.ErrClosed) {
		t.Fatal("失败后未关闭暂存件")
	}
}

func TestInterruptedVersionWriteCannotBecomeReceipt(t *testing.T) {
	for _, cause := range []error{windows.ERROR_DISK_FULL, windows.ERROR_ACCESS_DENIED} {
		for _, atSync := range []bool{false, true} {
			root := t.TempDir()
			v, w := revisionFixture(t, root)
			interruptWrite(t, v, w, cause, atSync)
			if result, err := v.RecoverReplacement(t.Context(), w); !errors.Is(err, ErrReplacementFrozen) || result != (Baseline{}) {
				t.Fatal("把故障后的无身份文件认作提交结果", err)
			}
			assertContents(t, v.dir.path, w.Path, draftNote)
			want := revisedNote
			if !atSync {
				want = want[:len(want)/2]
			}
			assertContents(t, root, "private/history/O1/pending", want)
		}
	}
}

func TestUnableToSaveAttemptOrReceipt(t *testing.T) {
	for _, slot := range []string{"1.json", "0.json"} {
		root := t.TempDir()
		ready, _ := prepareChange(t, root)
		w, v := ready.record.Write, ready.vault
		t.Run(slot, func(t *testing.T) {
			dir, err := os.OpenRoot(filepath.Join(root, "private/replacements/O1"))
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			holdForReading(t, dir, slot)
			if result, err := ready.Commit(t.Context()); err == nil || result != (Baseline{}) {
				t.Fatal("无法记账时报告成功")
			}
			if _, err := ready.Commit(t.Context()); err == nil {
				t.Fatal("沿用旧句柄重试")
			}
		})
		result, err := v.RecoverReplacement(t.Context(), w)
		if slot == "1.json" {
			if !errors.Is(err, ErrNotReplaced) {
				t.Fatal("没有尝试记录不应写入", err)
			}
			assertContents(t, v.dir.path, w.Path, draftNote)
		} else {
			if err != nil || result.Digest != w.Digest {
				t.Fatal("未补回执", err)
			}
			assertContents(t, v.dir.path, w.Path, revisedNote)
		}
	}
}
