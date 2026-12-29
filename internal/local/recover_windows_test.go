package local

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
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

func TestDiscardUnstartedDoesNotReadOriginal(t *testing.T) {
	ready, work := prepareChange(t, t.TempDir())
	w := ready.record.Write
	name := filepath.Join(ready.vault.dir.path, w.Path)
	if err := os.Rename(name, name+".moved"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := ready.Discard(); !errors.Is(err, ErrNotReplaced) || errors.Is(err, ErrReplacementCleanup) {
			t.Fatal("未开始的决定不能单独停止", err)
		}
	}
	if _, err := os.Stat(filepath.Join(work, "pending")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("临时件未清理")
	}
	if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("停止时重新创建了原名")
	}
	assertContents(t, ready.vault.dir.path, w.Path+".moved", draftNote)
	if _, err := ready.Commit(t.Context()); err == nil {
		t.Fatal("取消后仍可提交")
	}
}

func TestDiscardCannotDecideAnUnknownAttempt(t *testing.T) {
	ready, work := prepareChange(t, t.TempDir())
	interruptAfterReplace(t, ready)
	if err := ready.Discard(); !errors.Is(err, ErrReplacementUncertain) {
		t.Fatal("把可能已完成的替换判为取消", err)
	}
	assertContents(t, work, "actual", draftNote)
	if _, err := ready.vault.RecoverReplacement(t.Context(), ready.record.Write); err != nil {
		t.Fatal(err)
	}
}

func TestSharingFailureDuringReconciliation(t *testing.T) {
	for _, name := range []string{"target", "actual", "proposal", "capture", "publish"} {
		t.Run(name, func(t *testing.T) {
			ready, work := prepareChange(t, t.TempDir())
			w, v := ready.record.Write, ready.vault
			busy := filepath.Join(work, name)
			if name == "capture" || name == "publish" {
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
				if err := paths.captureOld(); err != nil {
					t.Fatal(err)
				}
				if err := s.close(); err != nil {
					t.Fatal(err)
				}
				busy = filepath.Join(work, ready.record.Capture)
			} else {
				interruptAfterReplace(t, ready)
			}
			if name == "target" {
				busy = filepath.Join(v.dir.path, w.Path)
			}
			t.Run("占用", func(t *testing.T) {
				p, err := windows.UTF16PtrFromString(busy)
				if err != nil {
					t.Fatal(err)
				}
				var share uint32
				if name == "publish" {
					share = windows.FILE_SHARE_READ
				}
				h, err := windows.CreateFile(p, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, 0, 0)
				if err != nil {
					t.Fatal(err)
				}
				defer windows.CloseHandle(h)
				if got, err := v.RecoverReplacement(t.Context(), w); !errors.Is(err, ErrReplacementBusy) || got != (Baseline{}) {
					t.Error("短暂占用不应冻结", err)
				}
				if _, rev, err := v.dir.data.readReplacement(w.Operation); rev != 3 || err != nil {
					t.Error("占用改变了回执状态", err)
				}
			})
			if got, err := v.RecoverReplacement(t.Context(), w); got != ready.record.after() || err != nil {
				t.Fatal("文件空闲后应只补回执", err)
			}
			assertContents(t, work, "actual", draftNote)
		})
	}
}

func TestKnownLostHistoryFreezesJustThatTarget(t *testing.T) {
	root := t.TempDir()
	ready, work := prepareChange(t, root)
	v, w := ready.vault, ready.record.Write
	if err := os.Rename(work, filepath.Join(root, "moved")); err != nil {
		t.Fatal(err)
	}
	if _, err := v.RecoverReplacement(t.Context(), w); !errors.Is(err, ErrReplacementFrozen) {
		t.Fatal("已知目标未冻结", err)
	}
	w.Operation, w.Decision = "O2", "P2"
	if _, err := v.StageReplacement(t.Context(), w, []byte(revisedNote)); !errors.Is(err, ErrReplacementFrozen) {
		t.Fatal("原目标仍可再次准备", err)
	}
	if err := os.Rename(filepath.Dir(work), filepath.Join(root, "empty-history")); err != nil {
		t.Fatal(err)
	}
	w.Note, w.Path = "N3", "另一个.md"
	w.Before = putVersion(t, v.dir.root, w.Path, "无关")
	if _, err := v.StageReplacement(t.Context(), w, []byte(revisedNote)); err != nil {
		t.Fatal("已知目标冻结不应阻断另一项", err)
	}
}

func TestCleanupFailureDoesNotHidePersistedOutcome(t *testing.T) {
	for _, stale := range []bool{false, true} {
		ready, work := prepareChange(t, t.TempDir())
		w, v := ready.record.Write, ready.vault
		reason := ErrNotReplaced
		if stale {
			reason = ErrReplacementChanged
			addFile(t, v.dir.path, w.Path, []byte("外部编辑"))
			if _, err := ready.Commit(t.Context()); !errors.Is(err, reason) {
				t.Fatal(err)
			}
		} else if err := ready.Discard(); !errors.Is(err, reason) {
			t.Fatal(err)
		}
		if err := os.Rename(work, work+".moved"); err != nil {
			t.Fatal(err)
		}
		for _, replace := range []bool{false, true} {
			if replace {
				addFile(t, work, "pending", []byte(revisedNote))
			}
			_, err := v.RecoverReplacement(t.Context(), w)
			if !errors.Is(err, ErrReplacementCleanup) || !errors.Is(err, reason) {
				t.Error("清理异常掩盖了写入的确定结果", err)
			}
			if replace {
				assertContents(t, work, "pending", revisedNote)
			}
		}
	}
}

func TestRecoveryBusyBeforeStage(t *testing.T) {
	root := t.TempDir()
	v, w := revisionFixture(t, root)
	site, err := v.noteSite(w.Path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := site.remember(t.Context(), w, []byte(revisedNote))
	if err != nil {
		t.Fatal(err)
	}
	if err := site.close(); err != nil {
		t.Fatal(err)
	}
	d := v.dir.data
	if err := d.saveReplacement(r, 0); err != nil {
		t.Fatal(err)
	}
	t.Run("独占历史文件", func(t *testing.T) {
		file := filepath.Join(root, "private/history/O1/previous")
		p, err := windows.UTF16PtrFromString(file)
		if err != nil {
			t.Fatal(err)
		}
		h, err := windows.CreateFile(p, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(h)
		if _, err := v.RecoverReplacement(t.Context(), w); !errors.Is(err, ErrReplacementBusy) {
			t.Fatal("第一代历史被占用也应允许复查", err)
		}
	})
	if _, err := v.RecoverReplacement(t.Context(), w); !errors.Is(err, ErrNotReplaced) {
		t.Fatal(err)
	}
}
