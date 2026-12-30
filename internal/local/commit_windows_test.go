package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func prepareChange(t *testing.T, root string) (*StagedReplacement, string) {
	t.Helper()
	v, w := revisionFixture(t, root)
	ready, err := v.StageReplacement(t.Context(), w, []byte(revisedNote))
	if err != nil || ready == nil {
		t.Fatal("未完成测试准备", err)
	}
	return ready, filepath.Join(root, "private", "history", w.Operation)
}

func TestReplaceNoteOnNTFS(t *testing.T) {
	ready, work := prepareChange(t, t.TempDir())
	w := ready.record.Write
	v := ready.vault
	expected := Baseline{Identity: ready.record.Pending, Digest: w.Digest}
	after, err := ready.Commit(t.Context())
	if err != nil || after != expected {
		t.Fatal("没有返回核实的写入版本", err)
	}
	assertContents(t, v.dir.path, w.Path, revisedNote)
	assertContents(t, work, "actual", draftNote)
	assertContents(t, work, "previous", draftNote)
	assertContents(t, work, "proposal", revisedNote)
	if _, err := os.Stat(filepath.Join(work, "pending")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("成功后仍有待提交件")
	}
	r, rev, err := v.dir.data.readReplacement(w.Operation)
	if err != nil || rev != 4 || r.Write != w || r.Pending != after.Identity {
		t.Fatal("没有持久回执", err)
	}
	addFile(t, v.dir.path, w.Path, []byte("后续人工版本"))
	if _, err := ready.Commit(t.Context()); err == nil {
		t.Fatal("已提交句柄可重放")
	}
	assertContents(t, v.dir.path, w.Path, "后续人工版本")
}

func TestRejectChangedNoteOrEvidenceAfterStage(t *testing.T) {
	for _, change := range []string{"cancel", "edit", "recreate", "replace-parent", "case", "access", "temporary", "swap", "proposal", "history", "backup", "record", "move-work", "lock"} {
		t.Run(change, func(t *testing.T) {
			root := t.TempDir()
			ready, work := prepareChange(t, root)
			w := ready.record.Write
			v := ready.vault
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			path := filepath.Join(v.dir.path, w.Path)
			expected := draftNote
			move := func(a, b string) {
				t.Helper()
				if err := os.Rename(a, b); err != nil {
					t.Fatal(err)
				}
			}
			switch change {
			case "cancel":
				cancel()
			case "edit":
				expected = draftNote + "# 人工"
				addFile(t, v.dir.path, w.Path, []byte(expected))
			case "recreate":
				move(path, path+".old")
				addFile(t, v.dir.path, w.Path, []byte(expected))
			case "replace-parent":
				parent := filepath.Dir(path)
				move(parent, parent+"2")
				if err := os.Mkdir(parent, 0700); err != nil {
					t.Fatal(err)
				}
				move(filepath.Join(parent+"2", filepath.Base(path)), path)
			case "case":
				move(path, path[:len(path)-2]+"MD")
			case "access":
				defer recordPermissions(t, path)()
			case "temporary":
				addFile(t, work, "pending", []byte("另一份暂存"))
			case "swap":
				move(filepath.Join(work, "pending"), filepath.Join(work, "old"))
				addFile(t, work, "pending", []byte(revisedNote))
			case "proposal":
				addFile(t, work, "proposal", []byte("改过的拟写版"))
			case "history":
				addFile(t, work, "previous", []byte("损坏的历史"))
			case "backup":
				addFile(t, work, "actual", []byte("无关备份"))
			case "record":
				addFile(t, root, "private/replacements/O1/0.json", []byte("损坏的意图"))
			case "move-work":
				move(work, work+"2")
				if err := os.Mkdir(work, 0700); err != nil {
					t.Fatal(err)
				}
				for _, name := range []string{"previous", "proposal", "pending"} {
					move(filepath.Join(work+"2", name), filepath.Join(work, name))
				}
			case "lock":
				dir, err := v.dir.root.OpenRoot("网络")
				if err != nil {
					t.Fatal(err)
				}
				defer dir.Close()
				holdForReading(t, dir, "笔记.md")
			}
			result, err := ready.Commit(ctx)
			if err == nil || result != (Baseline{}) || change == "lock" && !errors.Is(err, ErrReplacementBusy) ||
				change == "cancel" && !errors.Is(err, context.Canceled) || change == "edit" && !errors.Is(err, ErrReplacementChanged) {
				t.Fatal("结果没有按实际拒绝原因返回", err)
			}
			assertContents(t, v.dir.path, w.Path, expected)
			if change == "backup" {
				assertContents(t, work, "actual", "无关备份")
			}
			if change == "temporary" {
				assertContents(t, work, "pending", "另一份暂存")
			}
			if change == "edit" {
				addFile(t, v.dir.path, w.Path, []byte(draftNote))
				if _, err := ready.Commit(t.Context()); err == nil {
					t.Fatal("改回原样又能沿用旧确认")
				}
				assertContents(t, v.dir.path, w.Path, draftNote)
			}
		})
	}
}

func TestLateExternalSaveFreezesNote(t *testing.T) {
	for _, sameBytes := range []bool{false, true} {
		ready, work := prepareChange(t, t.TempDir())
		v, w := ready.vault, ready.record.Write
		s, err := ready.start(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		paths, pending, err := s.guardReplacement(ready.record)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.checkHandoff(ready.record); err != nil {
			t.Fatal(err)
		}
		// 真实最后检查后，禁止原地改写，但外部编辑器可用新文件抢占旧名。
		external := "保存发生在最后核对后"
		if sameBytes {
			external = draftNote
		}
		name := filepath.Join(v.dir.path, w.Path)
		if err := os.WriteFile(name, []byte("并发改写"), 0600); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			t.Fatal("原件未限制并发改写", err)
		}
		_, editor := isolatedPair(t)
		putVersion(t, editor, "pending", external)
		if err := replaceFile(s.parent, s.name, editor); err != nil {
			_ = pending.Close()
			_ = s.close()
			t.Fatal("模拟外部编辑器替换原件失败", err)
		}
		assertContents(t, editor.Name(), "actual", draftNote)
		if err := pending.Close(); err != nil {
			t.Fatal(err)
		}
		after, err := ready.applyAndConfirm(s, paths)
		if closeErr := s.close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if !errors.Is(err, ErrReplacementFrozen) || after != (Baseline{}) {
			t.Fatal("把并发覆盖记为成功", err)
		}
		assertContents(t, work, "actual", external)
		assertContents(t, work, "previous", draftNote)
		assertContents(t, work, "proposal", revisedNote)
		assertContents(t, v.dir.path, w.Path, revisedNote)
		w.Operation = "O2"
		w.Decision = "P2"
		w.Before = Baseline{Identity: ready.record.Pending, Digest: w.Digest}
		w.Digest = digest([]byte("再写"))
		if _, err := v.StageReplacement(t.Context(), w, []byte("再写")); !errors.Is(err, ErrReplacementFrozen) {
			t.Fatal("冻结后仍接受另一修改", err)
		}
	}
}

func TestReplacementRequiresFreshAttemptAfterCancel(t *testing.T) {
	ready, _ := prepareChange(t, t.TempDir())
	copyOfTicket := *ready
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ready.Commit(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := copyOfTicket.Commit(t.Context()); err == nil {
		t.Fatal("取消后复用句柄继续写入")
	}
	assertContents(t, ready.vault.dir.path, ready.record.Write.Path, draftNote)
}

func TestReplacementRechecksAfterSharingViolation(t *testing.T) {
	for _, edit := range []bool{false, true} {
		ready, _ := prepareChange(t, t.TempDir())
		v, w := ready.vault, ready.record.Write
		t.Run("占用", func(t *testing.T) {
			dir, err := v.dir.root.OpenRoot("网络")
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			holdForReading(t, dir, "笔记.md")
			if _, err := ready.Commit(t.Context()); !errors.Is(err, ErrReplacementBusy) {
				t.Fatal(err)
			}
			assertContents(t, v.dir.path, w.Path, draftNote)
		})
		if edit {
			addFile(t, v.dir.path, w.Path, []byte("外部修改"))
			if _, err := ready.Commit(t.Context()); !errors.Is(err, ErrReplacementChanged) {
				t.Fatal("解占后未复查", err)
			}
			assertContents(t, v.dir.path, w.Path, "外部修改")
		} else {
			if _, err := ready.Commit(t.Context()); err != nil {
				t.Fatal("解除占用后复查无法继续", err)
			}
			assertContents(t, v.dir.path, w.Path, revisedNote)
		}
	}
}

func TestRecheckFileAttributesAtSystemHandoff(t *testing.T) {
	for _, change := range []string{"case", "access", "pending", "switch", "hidden", "pending-case", "target-hidden", "readonly", "lost-intent", "changed-intent", "hardlink", "pending-link", "previous"} {
		t.Run(change, func(t *testing.T) {
			ready, work := prepareChange(t, t.TempDir())
			v, w := ready.vault, ready.record.Write
			site, err := ready.start(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer site.close()
			target := filepath.Join(v.dir.path, w.Path)
			pending := filepath.Join(work, "pending")
			changeAttrs := func(file string, attr uint32) {
				name, err := windows.UTF16PtrFromString(file)
				if err != nil {
					t.Fatal(err)
				}
				if err := windows.SetFileAttributes(name, attr); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = windows.SetFileAttributes(name, windows.FILE_ATTRIBUTE_NORMAL) })
			}
			switch change {
			case "case":
				err = os.Rename(target, target[:len(target)-2]+"MD")
			case "access":
				defer recordPermissions(t, target)()
			case "pending":
				addFile(t, work, "pending", []byte("未准许的内容"))
			case "switch":
				if err := os.Rename(pending, pending+".old"); err != nil {
					t.Fatal(err)
				}
				addFile(t, work, "pending", []byte(revisedNote))
			case "hidden":
				changeAttrs(pending, windows.FILE_ATTRIBUTE_HIDDEN)
			case "pending-case":
				err = os.Rename(pending, filepath.Join(work, "Pending"))
			case "lost-intent":
				before := filepath.Join(v.dir.data.private.Name(), "replacements")
				err = os.Rename(before, before+".moved")
			case "changed-intent":
				addFile(t, v.dir.data.private.Name(), "replacements/O1/1.json", []byte("损坏意图"))
			case "previous":
				addFile(t, work, "previous", []byte("修改过历史"))
			case "pending-link":
				err = os.Link(pending, pending+".linked")
			case "hardlink":
				err = os.Link(target, target+".linked")
			case "target-hidden":
				changeAttrs(target, windows.FILE_ATTRIBUTE_HIDDEN)
			case "readonly":
				changeAttrs(pending, windows.FILE_ATTRIBUTE_READONLY)
			}
			if err != nil {
				t.Fatal(err)
			}
			if result, err := ready.install(t.Context(), site); err == nil || result != (Baseline{}) {
				t.Error("末段属性或暂存有变仍记为成功")
			}
			assertContents(t, v.dir.path, w.Path, draftNote)
			if _, err := os.Stat(filepath.Join(work, "actual")); !errors.Is(err, os.ErrNotExist) {
				t.Error("条件已经失效仍执行替换")
			}
		})
	}
}

func TestNTFSHoldCurrentDuringReplace(t *testing.T) {
	target, work := isolatedPair(t)
	note := "文件.md"
	before := putVersion(t, target, note, draftNote)
	after := putVersion(t, work, "pending", revisedNote)
	path := filepath.Join(target.Name(), note)
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if err := os.WriteFile(path, []byte("并发写入"), 0600); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Fatal("没有拒绝并发写入", err)
	}
	if err := replaceFile(target, note, work); err != nil {
		t.Fatal("原件禁止共享写入时不能替换", err)
	}
	verifyVersion(t, work, "actual", draftNote, before)
	verifyVersion(t, target, note, revisedNote, after)
}

func TestLastMomentChangesToNamePermissionsAndBackup(t *testing.T) {
	for _, change := range []string{"acl", "case", "backup"} {
		t.Run(change, func(t *testing.T) {
			ready, work := prepareChange(t, t.TempDir())
			v, w := ready.vault, ready.record.Write
			site, err := ready.start(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer site.close()
			paths, pending, err := site.guardReplacement(ready.record)
			if err != nil {
				t.Fatal(err)
			}
			defer pending.Close()
			target := filepath.Join(v.dir.path, w.Path)
			switch change {
			case "acl":
				defer recordPermissions(t, target)()
			case "case":
				if err := os.Rename(target, target[:len(target)-2]+"MD"); err != nil {
					t.Fatal(err)
				}
			case "backup":
				addFile(t, work, "actual", []byte("无关文件"))
			}
			if _, err := ready.swap(t.Context(), site, paths, pending); err == nil {
				t.Error("末刻变化仍签回执")
			}
			assertContents(t, v.dir.path, w.Path, draftNote)
			if change == "backup" {
				assertContents(t, work, "actual", "无关文件")
			}
		})
	}
}

func TestBackupNameTakenAfterAllChecks(t *testing.T) {
	ready, work := prepareChange(t, t.TempDir())
	w := ready.record.Write
	s, err := ready.start(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	paths, pending, err := s.guardReplacement(ready.record)
	if err != nil {
		t.Fatal(err)
	}
	defer pending.Close()
	if err := s.checkHandoff(ready.record); err != nil {
		t.Fatal(err)
	}
	addFile(t, work, "actual", []byte("先占用的无关文件"))
	if err := pending.Close(); err != nil {
		t.Fatal(err)
	}
	result, err := ready.applyAndConfirm(s, paths)
	if !errors.Is(err, ErrReplacementFrozen) || result != (Baseline{}) {
		t.Fatal("同名时没有保留现场", err)
	}
	assertContents(t, work, "actual", "先占用的无关文件")
	assertContents(t, work, ready.record.Capture, draftNote)
	assertContents(t, ready.vault.dir.path, w.Path, revisedNote)
}

func TestInterruptedCaptureWithoutReceiptStopsNewIntent(t *testing.T) {
	ready, work := prepareChange(t, t.TempDir())
	v, w := ready.vault, ready.record.Write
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
	from := filepath.Join(v.dir.data.private.Name(), "replacements")
	if err := os.Rename(from, from+"-moved"); err != nil {
		t.Fatal(err)
	}
	w.Operation, w.Decision = "O2", "P2"
	w.Before = ready.record.after()
	w.Digest = digest([]byte("补充"))
	if _, err := v.StageReplacement(t.Context(), w, []byte("补充")); err == nil {
		t.Fatal("系统已替换，不能忽略尚未定名的实际备份")
	}
	assertContents(t, work, ready.record.Capture, draftNote)
}
