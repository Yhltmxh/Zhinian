package local

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// 在系统替换完成、回执尚未生成时停住。强停测试另用实际子进程。
func interruptAfterReplace(t *testing.T, ready *StagedReplacement) {
	t.Helper()
	s, err := ready.start(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	paths, pending, err := s.guardReplacement(ready.record)
	if err != nil {
		t.Fatal(err)
	}
	if err := pending.Close(); err != nil {
		t.Fatal(err)
	}
	if err := paths.apply(); err != nil {
		t.Fatal(err)
	}
	if err := s.close(); err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryConfirmsWithoutRewriting(t *testing.T) {
	ready, work := prepareChange(t, t.TempDir())
	v, w := ready.vault, ready.record.Write
	interruptAfterReplace(t, ready)
	name := filepath.Join(v.dir.path, w.Path)
	before, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []string{"decision", "after", "before", "path", "principal"} {
		invalid := w
		switch change {
		case "decision":
			invalid.Decision = "P2"
		case "after":
			invalid.Digest = digest([]byte("另一篇"))
		case "before":
			invalid.Before.Identity = w.Digest
		case "path":
			invalid.Path = "另一篇.md"
		case "principal":
			invalid.Principal = "Another"
		}
		if _, err := v.RecoverReplacement(t.Context(), invalid); !errors.Is(err, ErrReplacementChanged) {
			t.Fatal("用错误的决定补回执", err)
		}
	}
	for range 2 {
		result, err := v.RecoverReplacement(t.Context(), w)
		if err != nil || result.Identity != ready.record.Pending || result.Digest != w.Digest {
			t.Fatal("没有查回移入版本", err)
		}
	}
	after, err := os.Stat(name)
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("重放了笔记")
	}
	assertContents(t, work, "actual", draftNote)
	addFile(t, v.dir.path, w.Path, []byte("成功后手工编辑"))
	if result, err := v.RecoverReplacement(t.Context(), w); err != nil || result.Digest != w.Digest {
		t.Fatal("历史回执不能代替当前文件，也不该消失", err)
	}
	assertContents(t, v.dir.path, w.Path, "成功后手工编辑")
}

func TestRecoverOnlyIntactPreparation(t *testing.T) {
	for _, started := range []bool{false, true} {
		ready, work := prepareChange(t, t.TempDir())
		v, w := ready.vault, ready.record.Write
		addFile(t, work, "else.pending", []byte("无关临时件"))
		if started {
			s, err := ready.start(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if err := s.close(); err != nil {
				t.Fatal(err)
			}
		}
		for range 2 {
			result, err := v.RecoverReplacement(t.Context(), w)
			if result != (Baseline{}) || !errors.Is(err, ErrNotReplaced) || errors.Is(err, ErrReplacementCleanup) {
				t.Fatal("未完成的写入未正确收尾", err)
			}
		}
		if _, err := os.Stat(filepath.Join(work, "pending")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("没有清理已登记的本次临时件")
		}
		assertContents(t, work, "previous", draftNote)
		assertContents(t, work, "proposal", revisedNote)
		assertContents(t, work, "else.pending", "无关临时件")
		assertContents(t, v.dir.path, w.Path, draftNote)
		if _, err := ready.Commit(t.Context()); err == nil {
			t.Fatal("已确认停止的意图又能执行")
		}
		w.Operation = "O2"
		if _, err := v.StageReplacement(t.Context(), w, []byte(revisedNote)); err == nil {
			t.Fatal("换号复用已停止的决定")
		}
		w.Decision = "P2"
		if _, err := v.StageReplacement(t.Context(), w, []byte(revisedNote)); err != nil {
			t.Fatal("新决定不能独立准备", err)
		}
	}
}

func TestRecoveryConflictsKeepEveryVersion(t *testing.T) {
	for _, change := range []string{"actual", "no-backup", "other-body", "no-target", "same-bytes", "old-name", "no-stage", "changed-work"} {
		t.Run(change, func(t *testing.T) {
			ready, work := prepareChange(t, t.TempDir())
			v, w := ready.vault, ready.record.Write
			target := filepath.Join(v.dir.path, w.Path)
			moved := change != "no-stage" && change != "changed-work"
			if moved {
				interruptAfterReplace(t, ready)
			}
			move := func(file string) {
				t.Helper()
				if err := os.Rename(file, file+".aside"); err != nil {
					t.Fatal(err)
				}
			}
			switch change {
			case "actual":
				addFile(t, work, "actual", []byte("真实外改"))
			case "no-backup":
				move(filepath.Join(work, "actual"))
			case "other-body":
				addFile(t, v.dir.path, w.Path, []byte("第三种内容"))
			case "no-target":
				move(target)
			case "same-bytes":
				move(target)
				addFile(t, v.dir.path, w.Path, []byte(revisedNote))
			case "old-name":
				addFile(t, work, "pending", []byte("同名无关"))
			case "no-stage":
				move(filepath.Join(work, "pending"))
			case "changed-work":
				move(filepath.Join(work, "pending"))
				addFile(t, work, "pending", []byte(revisedNote))
			}
			for range 2 {
				result, err := v.RecoverReplacement(t.Context(), w)
				if result != (Baseline{}) || !errors.Is(err, ErrReplacementFrozen) {
					t.Fatal("未冻结异常现场", err)
				}
			}
			assertContents(t, work, "previous", draftNote)
			assertContents(t, work, "proposal", revisedNote)
			switch change {
			case "actual":
				assertContents(t, work, "actual", "真实外改")
			case "no-target":
				if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("自动重建了原名")
				}
			case "other-body":
				assertContents(t, v.dir.path, w.Path, "第三种内容")
			case "old-name":
				assertContents(t, work, "pending", "同名无关")
			case "changed-work":
				assertContents(t, work, "pending", revisedNote)
			}
		})
	}
}

func TestRecoveryCleanupIsRetryableAndExact(t *testing.T) {
	for _, swap := range []bool{false, true} {
		ready, work := prepareChange(t, t.TempDir())
		v, w := ready.vault, ready.record.Write
		t.Run("占用临时件", func(t *testing.T) {
			dir, err := os.OpenRoot(work)
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			holdForReading(t, dir, "pending")
			if _, err := v.RecoverReplacement(t.Context(), w); !errors.Is(err, ErrReplacementCleanup) || !errors.Is(err, ErrNotReplaced) {
				t.Fatal("没有保留清理待办", err)
			}
			assertContents(t, work, "pending", revisedNote)
		})
		name := filepath.Join(work, "pending")
		if swap {
			if err := os.Rename(name, name+".moved"); err != nil {
				t.Fatal(err)
			}
			addFile(t, work, "pending", []byte(revisedNote))
		}
		_, err := v.RecoverReplacement(t.Context(), w)
		if !errors.Is(err, ErrNotReplaced) || errors.Is(err, ErrReplacementCleanup) != swap {
			t.Fatal("补清理未复查身份", err)
		}
		if swap {
			assertContents(t, work, "pending", revisedNote)
		} else if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("清理没有完成")
		}
		assertContents(t, v.dir.path, w.Path, draftNote)
	}
}
