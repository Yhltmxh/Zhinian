package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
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
		external := "保存发生在最后核对后"
		if sameBytes {
			external = draftNote
			name := filepath.Join(v.dir.path, w.Path)
			if err := os.Rename(name, name+".moved"); err != nil {
				t.Fatal(err)
			}
		}
		addFile(t, v.dir.path, w.Path, []byte(external))
		after, err := ready.install(s)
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
