package app

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDifferentPreviewCannotStealInterruptedDecision(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := t.TempDir()
	a := openApp(t, root)
	defer closeApp(t, a)
	defer a.Stop()
	first := preview(t, a, "1")
	next := preview(t, a, "2")
	c := selectionCommand(t, a, first, "3", 0)
	target := filepath.Join(root, "sources")
	if err := os.WriteFile(target, []byte("测试占位"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SubmitImport(t.Context(), c); !errors.Is(err, ErrStorage) {
		t.Fatal("未命中授权成功、签收未完成的边界", err)
	}
	if err := os.Rename(target, filepath.Join(root, "occupied")); err != nil {
		t.Fatal(err)
	}
	changed := c
	changed.PreviewID = next.ID
	if _, err := a.SubmitImport(t.Context(), changed); !errors.Is(err, ErrConflict) {
		t.Error("换清单仍沿用旧许可", err)
	}
	admit(t, a, c)
}

func TestMissingCancelledJobCannotReplayAsNewSelection(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := t.TempDir()
	var cmd ImportCommand
	t.Run("已明确整批取消", func(t *testing.T) {
		a := openApp(t, root)
		defer closeApp(t, a)
		defer a.Stop()
		cmd = selectionCommand(t, a, preview(t, a, "1"), "2", 0)
		j := admit(t, a, cmd)
		if _, err := a.Cancel(t.Context(), j.ID, CancelCommand{RequestKey: demoKey, ExpectedRevision: 1, All: true}); err != nil {
			t.Fatal(err)
		}
	})
	if err := os.Rename(filepath.Join(root, "private", "tasks", jobID(cmd.RequestKey)), filepath.Join(root, "lost")); err != nil {
		t.Fatal(err)
	}
	a := openApp(t, root)
	defer closeApp(t, a)
	defer a.Stop()
	cmd.PreviewID = preview(t, a, "3").ID
	if _, err := a.SubmitImport(t.Context(), cmd); !errors.Is(err, ErrConflict) {
		t.Fatal("被取消任务通过另一清单恢复", err)
	}
	if list, err := a.Jobs(); err != nil || len(list.Jobs) != 0 {
		t.Fatal("出现重复任务", err)
	}
}

func TestImportNeverBorrowsAnotherGrant(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	one := admit(t, a, selectionCommand(t, a, preview(t, a, "1"), "2", 0))
	first, _, err := a.load(one.ID)
	if err != nil {
		t.Fatal(err)
	}
	batch, err := first.batch()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Revoke(t.Context(), RevokeCommand{Decision: decide(t, a, "3"), Grant: batch.Grant}); err != nil {
		t.Fatal(err)
	}
	two := admit(t, a, selectionCommand(t, a, preview(t, a, "4"), "5", 0))
	second, _, err := a.load(two.ID)
	if err != nil {
		t.Fatal(err)
	}
	later, err := second.batch()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Cancel(t.Context(), two.ID, CancelCommand{RequestKey: demoKey, ExpectedRevision: 1, All: true}); err != nil {
		t.Fatal(err)
	}
	first.State = "running"
	if !first.valid(one.ID, 2) {
		t.Fatal("合法对照记录异常")
	}
	batch.Grant = later.Grant
	first.Input, err = json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	first.Hash = first.fingerprint()
	if _, err := a.save(first, 1); err != nil {
		t.Fatal(err)
	}
	if err := a.runJob(t.Context(), one.ID); !errors.Is(err, ErrIsolated) {
		t.Error("错配授权未隔离", err)
	}
	if ids, err := a.data.SnapshotIDs("archive"); err != nil || len(ids) != 0 {
		t.Error("串用另一任务的授权生成原文")
	}
}
