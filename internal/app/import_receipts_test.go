package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

// 保留首项文件与完成证据，故意不写回任务进度。关闭实例后才能移动记录。
func interruptedImport(t *testing.T, dir, area string) (id, grant, entry, file string) {
	t.Helper()
	a := openApp(t, dir)
	defer closeApp(t, a)
	defer a.Stop()
	j := admit(t, a, selectionCommand(t, a, preview(t, a, "1"), "2", 0, 1))
	id = j.ID
	r, _, err := a.claim(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	b, err := r.batch()
	if err != nil {
		t.Fatal(err)
	}
	grant = b.Grant
	file = filepath.Join(dir, "sources", "example", b.Records[0].Ref.ID, "对话.md")
	if result, err := a.archiveItem(t.Context(), r, 0); err != nil || result.Outcome != "done" {
		t.Fatal("未确认首项", err)
	}
	ids, err := a.data.SnapshotIDs(area)
	if err != nil || len(ids) != 1 {
		t.Fatal("未找到原记录", err)
	}
	entry = filepath.Join(dir, "private", area, ids[0])
	return
}

// 文件已确认但任务还停在领取那一代。模拟两次重新启动之间证据暂时不可读。
// 保留另一项的完成或取消结果，原文已被用户改名并加上批注。
func TestImportReceiptRestoredAfterRestart(t *testing.T) {
	for _, area := range []string{"archive", "writes"} {
		t.Run(area, func(t *testing.T) {
			t.Setenv("LOCALAPPDATA", t.TempDir())
			dir := t.TempDir()
			id, grant, entry, file := interruptedImport(t, dir, area)
			away := filepath.Join(dir, "away")
			if err := os.Rename(entry, away); err != nil {
				t.Fatal(err)
			}
			moved := file + ".moved.md"
			if err := os.Rename(file, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(moved, []byte("人工批注"), 0600); err != nil {
				t.Fatal(err)
			}
			wantState, second, rows := "completed", "done", 2
			cancel := CancelCommand{RequestKey: secondKey, ExpectedRevision: 3, All: true}
			t.Run("回执暂缺", func(t *testing.T) {
				a := openApp(t, dir)
				defer closeApp(t, a)
				defer a.Stop()
				r, _, err := a.load(id)
				if err != nil {
					t.Fatal(err)
				}
				if err := a.complete(t.Context(), id, r.Hash, 0, Item{}); err != nil {
					t.Fatal(err)
				}
				if area == "writes" {
					wantState, second, rows = "cancelled", "skipped", 1
					if _, err := a.Cancel(t.Context(), id, cancel); err != nil {
						t.Fatal(err)
					}
				}
				if err := a.runJob(t.Context(), id); err != nil {
					t.Fatal(err)
				}
				if _, err := a.Revoke(t.Context(), RevokeCommand{Decision: decide(t, a, "3"), Grant: grant}); err != nil {
					t.Fatal(err)
				}
				j, err := a.GetJob(id)
				if err != nil || j.Revision != 4 || j.State != wantState || j.Items[0].Reason != "storage" || j.Items[1].Outcome != second {
					t.Fatal("核对异常拖住了独立项或误报成功", err)
				}
			})
			if err := os.Rename(away, entry); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				synctest.Test(t, func(t *testing.T) {
					a := openApp(t, dir)
					defer closeApp(t, a)
					stop := runWorker(t, a)
					defer stop()
					j := jobNow(t, a, id, wantState)
					if j.Revision != 5 || j.Items[0] != (Item{Outcome: "done"}) || j.Items[1].Outcome != second {
						t.Fatal("未按原决定只补记完成项", j.Revision, j.Items)
					}
					if wantState == "cancelled" {
						if replay, err := a.Cancel(t.Context(), id, cancel); err != nil || replay.Revision != j.Revision || replay.Items[1].Outcome != second {
							t.Fatal("取消回执失效", err)
						}
					}
					r, _, err := a.load(id)
					if err != nil || r.Material[0] != nil {
						t.Fatal("补记后仍保留待办材料", err)
					}
					cat, err := a.Archives(t.Context())
					if err != nil || len(cat.Rows) != rows {
						t.Fatal("归档清单未恢复", err)
					}
					for _, row := range cat.Rows {
						if row.State != "locked" {
							t.Fatal("补记进度不应取得读权")
						}
					}
					time.Sleep(21 * time.Second)
					if jobNow(t, a, id, wantState).Revision != j.Revision {
						t.Fatal("周期扫描重复补记")
					}
				})
			}
			if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("重新生成了原文", err)
			}
			if data, err := os.ReadFile(moved); err != nil || string(data) != "人工批注" {
				t.Fatal("影响了用户改名或批注", err)
			}
		})
	}
}

// 直接留下旧版的任务快照。首项由另一批接手成功，第二项从未写入。
// 本批仍有保存许可也不能自动重试，补记只认本次交接。
func TestImportReceiptMustBelongToOriginalGrant(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	ctx := t.Context()
	dir := t.TempDir()
	a := openApp(t, dir)
	defer closeApp(t, a)
	defer a.Stop()
	first := admit(t, a, selectionCommand(t, a, preview(t, a, "1"), "2", 0, 1))
	r, _, err := a.claim(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i := range r.Items {
		r.record(i, Item{Outcome: "failed", Reason: "storage"})
		if _, err := a.save(r, uint64(2+i)); err != nil {
			t.Fatal(err)
		}
	}
	later := admit(t, a, selectionCommand(t, a, preview(t, a, "3"), "4", 0))
	runOneJob(t, a, later)
	if err := a.runJob(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	got, err := a.GetJob(first.ID)
	if err != nil || got.Revision != 4 || got.Items[0].Reason != "storage" || got.Items[1].Reason != "storage" {
		t.Fatal("误用了另一批的交接或重新执行", err)
	}
	ids, err := a.data.SnapshotIDs("writes")
	if err != nil || len(ids) != 1 {
		t.Fatal("存在新的写入意图", err)
	}
	cat, err := a.Archives(ctx)
	if err != nil || len(cat.Rows) != 1 || cat.Rows[0].JobID != later.ID {
		t.Fatal("原任务占用了另一批的成功引用", err)
	}
}

func TestImportCorrectionHistory(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	j := admit(t, a, selectionCommand(t, a, preview(t, a, "1"), "2", 0, 1, 2))
	runOneJob(t, a, j)
	r, current, err := a.load(j.ID)
	if err != nil || current.Revision != 5 {
		t.Fatal("基线任务异常", err)
	}
	// 两次重启恢复的项可以不同，次序与原任务的处理顺序无关。
	r.Corrections = []int{2, 1}
	if !r.valid(j.ID, 7) || r.Items[0].Outcome != "done" || r.valid(j.ID, 6) || r.valid(j.ID, 8) {
		t.Fatal("补记修订回放错误或改写了输入")
	}
	for _, numbers := range [][]int{{0}, {4}, {-1}, {2, 2}, {1, 2, 3, 1}} {
		r.Corrections = numbers
		if r.valid(j.ID, 5+uint64(len(numbers))) {
			t.Fatal("接受无效的补记号")
		}
	}
	r.Corrections = []int{1}
	r.Items[0] = Item{Outcome: "reused", Reason: "duplicate"}
	if r.valid(j.ID, 6) {
		t.Fatal("复用不是本次交接")
	}
}

// 首项缺映射，第二项因权限记录不可核实而暂停。用户直接停止剩余工作也是一次结束，
// 不应等重启才记录已完成的交接，也不应把更正挤入取消本身的回执。
func TestImportReceiptAfterPausedCancellation(t *testing.T) {
	for _, all := range []bool{true, false} {
		t.Setenv("LOCALAPPDATA", t.TempDir())
		dir := t.TempDir()
		id, grant, entry, _ := interruptedImport(t, dir, "archive")
		policy := filepath.Join(dir, "private", "policy", "local")
		for _, file := range []string{entry, policy} {
			if err := os.Rename(file, file+".away"); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Test(t, func(t *testing.T) {
			a := openApp(t, dir)
			defer closeApp(t, a)
			stop := runWorker(t, a)
			defer stop()
			paused := jobNow(t, a, id, "paused")
			if paused.Revision != 4 || paused.Items[0].Reason != "storage" {
				t.Fatal("未在首项之后暂停")
			}
			for _, file := range []string{entry, policy} {
				if err := os.Rename(file+".away", file); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := a.Revoke(t.Context(), RevokeCommand{Decision: decide(t, a, "3"), Grant: grant}); err != nil {
				t.Fatal(err)
			}
			cancel := CancelCommand{RequestKey: secondKey, ExpectedRevision: 4, All: all}
			state := "cancelled"
			if !all {
				cancel.Item, state = 2, "completed"
			}
			result, err := a.Cancel(t.Context(), id, cancel)
			if err != nil || result.Revision != 5 || result.Items[0].Reason != "storage" || result.Items[1].Outcome != "skipped" {
				t.Fatal("取消回执应只改剩余项", err)
			}
			j := jobNow(t, a, id, state)
			if j.Revision != 6 || j.Items[0].Outcome != "done" || j.Items[1].Outcome != "skipped" {
				t.Fatal("停止剩余工作后未补记先前的归档", j.Revision, j.Items)
			}
		})
	}
}

// 慢演示排在前面，固定“已扫描但未领取”的取消窗口。用归档交接计数观察额外核对，
// 只看任务修订不能发现重复读取和不必要的选样失效。
func TestImportReceiptCancelledBeforeClaim(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	a := openApp(t, dir)
	slow := submitDemo(t, a, demoKey, true)
	a.Stop()
	closeApp(t, a)
	id, _, entry, _ := interruptedImport(t, dir, "archive")
	if err := os.Rename(entry, filepath.Join(dir, "away")); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		a := openApp(t, dir)
		defer closeApp(t, a)
		r, _, err := a.load(id)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.complete(t.Context(), id, r.Hash, 0, Item{}); err != nil {
			t.Fatal(err)
		}
		stop := runWorker(t, a)
		defer stop()
		jobNow(t, a, slow.ID, "running")
		if _, err := a.Cancel(t.Context(), id, CancelCommand{RequestKey: secondKey, ExpectedRevision: 3, All: true}); err != nil {
			t.Fatal(err)
		}
		version := func() uint64 {
			a.mu.Lock()
			defer a.mu.Unlock()
			return a.importVersion
		}
		before := version()
		time.Sleep(time.Minute)
		jobNow(t, a, slow.ID, "completed")
		got := jobNow(t, a, id, "cancelled")
		if version() != before+1 || got.Revision != 4 || got.Items[0].Reason != "storage" {
			t.Fatal("终态回执未按领取时的实际状态核对一次")
		}
	})
}
