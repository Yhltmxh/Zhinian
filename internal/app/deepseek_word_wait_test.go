package app

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/model"
)

// 完整回执已经落稳。即使原任务正在等另一篇笔记释放定位锁，清理也应独立按许可办理。
func TestIsolatedCleanupBeforeWordPin(t *testing.T) {
	for _, action := range []string{"stage", "field", "cancel", "dispatch"} {
		t.Run(action, func(t *testing.T) {
			root := forceIsolatedStop(t, trialWordStep, "received")
			ctx, data := t.Context(), filepath.Join(root, "data")
			s := &trialReplies{}
			a, wire := isolatedApp(t, openExportApp(t, data, filepath.Join(root, "output")).data, s)
			defer closeApp(t, a)
			defer a.Stop()
			if _, err := a.data.OpenVault(filepath.Join(root, "vault")); err != nil {
				t.Fatal(err)
			}
			list, err := a.modelRecords(ctx)
			if err != nil || len(list) != 1 || list[0].Job.State != "running" {
				t.Fatal("缺少原任务", err)
			}
			r := list[0]
			f := noteTrial{noteCase: noteCase{a: a}, selection: r.Selection}
			keep := action == "dispatch"
			inWordRead(t, a, 1, func(ctx context.Context) error {
				return a.processModel(ctx, r)
			}, func() {
				a.mu.Lock()
				running := a.inFlight.approval == r.Job.Approval
				a.mu.Unlock()
				if !running {
					t.Fatal("未进入本地续验")
				}
				f.change(t, r.Job, action)
				for range 2 {
					a.checkResponses(ctx)
					out, e := model.Lookup(a.data, r.Job.ID, r.Job.Approval, r.Result)
					if e != nil || out.Staged != keep {
						t.Error("等待笔记期间没有独立按权核对暂存", e)
						return
					}
					if !keep {
						checkCleared(t, data)
					}
				}
			})
			panel := jobsPanel(t, a)
			want := "invalid"
			if keep {
				want = "waiting_review"
			}
			if panel.Gap || len(panel.Jobs) != 1 || panel.Jobs[0].State != want || panel.Usage.All.Total.Known != "150" {
				t.Fatal("原执行者没有按本次核对结算")
			}
			if !keep {
				checkCleared(t, data)
				if ids, e := a.data.SnapshotIDs("results"); e != nil || len(ids) != 0 {
					t.Fatal("擅自保存建议", e)
				}
			}
			s.check(t, wire, 0)
		})
	}
}
