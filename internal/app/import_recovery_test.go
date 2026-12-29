package app

import (
	"errors"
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
