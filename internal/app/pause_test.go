package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
)

func TestPauseOnUnknownPolicy(t *testing.T) {
	for _, op := range []string{"resume", "cancel", "revoked"} {
		t.Run(op, func(t *testing.T) {
			t.Setenv("LOCALAPPDATA", t.TempDir())
			root := t.TempDir()
			public := filepath.Join(root, "private", "policy", "local")
			away := filepath.Join(root, "moved")
			var waiting Job
			var grant string
			synctest.Test(t, func(t *testing.T) {
				a := openApp(t, root)
				defer closeApp(t, a)
				defer a.Stop()
				j := admit(t, a, selectionCommand(t, a, preview(t, a, "1"), "2", 0, 1, 2))
				status, err := a.Permissions()
				if err != nil || len(status.Grants) != 1 {
					t.Fatal("许可异常", err)
				}
				grant = status.Grants[0].ID
				if err := os.Rename(public, away); err != nil {
					t.Fatal(err)
				}
				next := submitDemo(t, a, secondKey, false)
				stop := runWorker(t, a)
				defer stop()
				waiting = jobNow(t, a, j.ID, "paused")
				if waiting.WaitReason != "policy" || waiting.Revision != 3 {
					t.Fatal("暂停原因或版本不符")
				}
				for _, item := range waiting.Items {
					if item.Outcome != "pending" {
						t.Fatal("共享问题被误记成单项失败")
					}
				}
				r, _, err := a.load(j.ID)
				if err != nil {
					t.Fatal(err)
				}
				r.Holds = append(r.Holds, hold{Before: 2, Reason: "policy", Continue: &ResumeCommand{RequestKey: demoKey, ExpectedRevision: 3}})
				r.State = "running"
				if r.valid(j.ID, 4) {
					t.Error("续办不属于该次暂停也被接受")
				}
				jobNow(t, a, next.ID, "completed")
				if ids, err := a.data.SnapshotIDs("archive"); len(ids) > 0 || err != nil {
					t.Fatal("权限表不明仍写入")
				}
				if _, err := a.Resume(t.Context(), j.ID, ResumeCommand{RequestKey: demoKey, ExpectedRevision: waiting.Revision}); !errors.Is(err, ErrStorage) {
					t.Fatal("问题仍在却可续办", err)
				}
			})
			if waiting.ID == "" {
				t.FailNow()
			}
			synctest.Test(t, func(t *testing.T) {
				a := openApp(t, root)
				defer closeApp(t, a)
				stop := runWorker(t, a)
				defer stop()
				jobNow(t, a, waiting.ID, "paused")
				if op == "cancel" {
					if _, err := a.Cancel(t.Context(), waiting.ID, CancelCommand{RequestKey: demoKey, ExpectedRevision: waiting.Revision, All: true}); err != nil {
						t.Fatal(err)
					}
					jobNow(t, a, waiting.ID, "cancelled")
					return
				}
				if err := os.Rename(away, public); err != nil {
					t.Fatal(err)
				}
				a.wake <- struct{}{}
				jobNow(t, a, waiting.ID, "paused")
				c := ResumeCommand{RequestKey: demoKey, ExpectedRevision: waiting.Revision}
				if op == "revoked" {
					if _, err := a.Revoke(t.Context(), RevokeCommand{Decision: decide(t, a, "3"), Grant: grant}); err != nil {
						t.Fatal(err)
					}
					if _, err := a.Resume(t.Context(), waiting.ID, c); !errors.Is(err, ErrDenied) {
						t.Fatal("用已撤销决定恢复", err)
					}
					return
				}
				if active, err := a.Resume(t.Context(), waiting.ID, c); err != nil || active.State != "running" || active.WaitReason != "" {
					t.Fatal("无法明确续办", err)
				}
				completed := jobNow(t, a, waiting.ID, "completed")
				if completed.Revision != 7 {
					t.Fatal("重复领取或进度有误", completed.Revision)
				}
				if again, err := a.Resume(t.Context(), waiting.ID, c); err != nil || again.Revision != completed.Revision {
					t.Fatal("重交再次执行", err)
				}
				c.ExpectedRevision++
				if _, err := a.Resume(t.Context(), waiting.ID, c); !errors.Is(err, ErrConflict) {
					t.Fatal("未拒绝改参")
				}
			})
		})
	}
}
