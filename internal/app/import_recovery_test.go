package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
)

// 模拟文件与归档映射都已确认，但任务记录仍停在领取后的那一代。
// 重启后立即取消或撤销，不能把已发生的写入记为跳过或权限拒绝。
func TestRecoveryBeforeCancelOrRevoke(t *testing.T) {
	for _, mode := range []string{"cancel", "revoke", "normal"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("LOCALAPPDATA", t.TempDir())
			var running Job
			var grant string
			t.Run("已交接未回写", func(t *testing.T) {
				a := openApp(t, dir)
				defer closeApp(t, a)
				defer a.Stop()
				p := preview(t, a, "1")
				j := admit(t, a, selectionCommand(t, a, p, "2", 0, 1))
				r, _, err := a.claim(t.Context(), j.ID)
				if err != nil {
					t.Fatal(err)
				}
				if item, err := a.archiveItem(t.Context(), r, 0); err != nil || item.Outcome != "done" {
					t.Fatal("没有执行归档", item, err)
				}
				b, err := r.batch()
				if err != nil {
					t.Fatal(err)
				}
				grant = b.Grant
				running, err = a.GetJob(j.ID)
				if err != nil || running.State != "running" || running.Items[0].Outcome != "pending" {
					t.Fatal("测试没有命中中断点")
				}
			})
			synctest.Test(t, func(t *testing.T) {
				a := openApp(t, dir)
				defer closeApp(t, a)
				defer a.Stop()
				switch mode {
				case "cancel":
					c := CancelCommand{RequestKey: secondKey, ExpectedRevision: running.Revision, All: true}
					if _, err := a.Cancel(t.Context(), running.ID, c); !errors.Is(err, ErrConflict) {
						t.Fatal("以过期进度跳过已归档项", err)
					}
					current, err := a.GetJob(running.ID)
					if err != nil || current.Items[0].Outcome != "done" || current.Items[1].Outcome != "pending" {
						t.Fatal("修正已完成项时顺带执行了其他动作", err)
					}
					c.ExpectedRevision = current.Revision
					if _, err := a.Cancel(t.Context(), current.ID, c); err != nil {
						t.Fatal(err)
					}
				case "revoke":
					if _, err := a.Revoke(t.Context(), RevokeCommand{Decision: decide(t, a, "3"), Grant: grant}); err != nil {
						t.Fatal(err)
					}
				}
				stop := runWorker(t, a)
				defer stop()
				state := "completed"
				if mode == "cancel" {
					state = "cancelled"
				}
				done := jobNow(t, a, running.ID, state)
				want := map[string]string{"cancel": "skipped", "revoke": "failed", "normal": "done"}[mode]
				if done.Items[0].Outcome != "done" || done.Items[1].Outcome != want {
					t.Fatal("既有成功被追溯修改或后续项越权", done.Items)
				}
			})
		})
	}
}

func TestCancelPausedReconcilesPreviousWrite(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := t.TempDir()
	ctx := t.Context()
	a := openApp(t, root)
	defer closeApp(t, a)
	defer a.Stop()
	j := admit(t, a, selectionCommand(t, a, preview(t, a, "1"), "2", 0, 1))
	r, _, err := a.claim(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if result, err := a.archiveItem(ctx, r, 0); err != nil || result.Outcome != "done" {
		t.Fatal("未命中归档已确认的时点", err)
	}
	file := filepath.Join(root, "private", "policy", "local")
	away := filepath.Join(root, "away")
	if err := os.Rename(file, away); err != nil {
		t.Fatal(err)
	}
	if err := a.runJob(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	paused, err := a.GetJob(j.ID)
	if err != nil || paused.State != "paused" {
		t.Fatal("未暂停", err)
	}
	c := CancelCommand{RequestKey: demoKey, ExpectedRevision: paused.Revision, All: true}
	if _, err := a.Cancel(ctx, j.ID, c); !errors.Is(err, ErrStorage) {
		t.Fatal("原决定不可核对时把已交接项当成跳过", err)
	}
	if err := os.Rename(away, file); err != nil {
		t.Fatal(err)
	}
	b, err := r.batch()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Revoke(ctx, RevokeCommand{Decision: decide(t, a, "3"), Grant: b.Grant}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Cancel(ctx, j.ID, c); !errors.Is(err, ErrConflict) {
		t.Fatal("没有按已完成交接修正暂停状态", err)
	}
	changed, err := a.GetJob(j.ID)
	if err != nil || changed.State != "paused" || changed.Items[0].Outcome != "done" || changed.Items[1].Outcome != "pending" {
		t.Fatal("未校正已完成项或错误派发", err)
	}
	c.ExpectedRevision = changed.Revision
	if _, err := a.Cancel(ctx, j.ID, c); err != nil {
		t.Fatal(err)
	}
	final, err := a.GetJob(j.ID)
	if err != nil || final.State != "cancelled" || final.Items[0].Outcome != "done" || final.Items[1].Outcome != "skipped" {
		t.Fatal("应当只停止第二项", err)
	}
}

func TestCancelWithMissingArchiveMapping(t *testing.T) {
	for _, mode := range []string{"整批", "仅第二项"} {
		t.Run(mode, func(t *testing.T) { cancelWithMissingMapping(t, mode == "仅第二项") })
	}
}

func cancelWithMissingMapping(t *testing.T, onlySecond bool) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	a := openApp(t, dir)
	defer closeApp(t, a)
	defer a.Stop()
	ctx := t.Context()
	j := admit(t, a, selectionCommand(t, a, preview(t, a, "1"), "2", 0, 1))
	r, _, err := a.claim(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if result, err := a.archiveItem(ctx, r, 0); err != nil || result.Outcome != "done" {
		t.Fatal("此前没有成功发布", err)
	}
	b, err := r.batch()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "private", "archive", b.Records[0].Ref.ID)
	away := filepath.Join(dir, "away")
	if err := os.Rename(file, away); err != nil {
		t.Fatal(err)
	}
	c := CancelCommand{RequestKey: secondKey, ExpectedRevision: 2, All: true}
	if _, err := a.Cancel(ctx, j.ID, c); !errors.Is(err, ErrStorage) {
		t.Fatal("现场不全时错误取消", err)
	}
	if current, err := a.GetJob(j.ID); err != nil || current.Revision != 2 || current.Items[0].Outcome != "pending" {
		t.Fatal("待办丢失", err)
	}
	want := "pending"
	if onlySecond {
		cancelSecond := CancelCommand{RequestKey: demoKey, ExpectedRevision: 2, Item: 2}
		got, err := a.Cancel(ctx, j.ID, cancelSecond)
		if err != nil || got.Items[0].Outcome != "pending" || got.Items[1].Outcome != "skipped" {
			t.Fatal("未能单独取消另一项", err)
		}
		c.ExpectedRevision = got.Revision
		want = "skipped"
	}
	if err := os.Rename(away, file); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Cancel(ctx, j.ID, c); !errors.Is(err, ErrConflict) {
		t.Fatal("恢复后没有纠正进度", err)
	}
	if current, err := a.GetJob(j.ID); err != nil || current.Items[0].Outcome != "done" || current.Items[1].Outcome != want {
		t.Fatal("更正结果错误", err)
	}
}
