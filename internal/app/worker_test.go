package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

// 在虚拟时钟内等工作协程到下一处稳定等待，真实落盘，不靠固定睡眠猜测执行顺序。
func runWorker(t *testing.T, a *App) func() {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- a.Run(t.Context()) }()
	synctest.Wait()
	return func() {
		a.Stop()
		if err := <-done; err != nil {
			t.Fatal("执行循环未正常收回", err)
		}
	}
}

func jobNow(t *testing.T, a *App, id, state string) Job {
	t.Helper()
	synctest.Wait()
	j, err := a.GetJob(id)
	if err != nil || j.State != state {
		t.Fatalf("期望任务 %s，实得 %s %v", state, j.State, err)
	}
	return j
}

// 复用备份边界测试的检查点。只在实际取得提交锁后让会话到期，锁外预查不能替代它。
func TestStopDeadlineAtCommit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := openApp(t, t.TempDir())
		defer closeApp(t, a)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		request := backupStopPoint{ctx, func() {
			if a.mu.TryLock() {
				a.mu.Unlock()
				return
			}
			<-ctx.Done()
		}}
		if err := a.RequestStop(request); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("提交锁内未复核请求期限")
		}
		if _, err := a.Submit(t.Context(), DemoCommand{RequestKey: demoKey}); err != nil {
			t.Fatal("请求失效却停服")
		}
	})
}

func TestRequestLifetimeAndOneWorker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := openApp(t, t.TempDir())
		defer closeApp(t, a)
		stop := runWorker(t, a)
		defer stop()
		// 已启动的 App 必须立即拒绝第二个循环，不能派发同一项两次。
		duplicate, abort := context.WithTimeout(t.Context(), time.Second)
		defer abort()
		if err := a.Run(duplicate); err == nil || duplicate.Err() != nil {
			t.Fatal("未拒绝第二个执行者")
		}
		request, disconnect := context.WithCancel(t.Context())
		receipt, err := a.Submit(request, DemoCommand{RequestKey: demoKey, Slow: true})
		if err != nil {
			t.Fatal(err)
		}
		disconnect()
		running := jobNow(t, a, receipt.ID, "running")
		if running.Revision != receipt.Revision+1 {
			t.Fatal("领取没有独立落盘")
		}
		next := submitDemo(t, a, secondKey, false)
		jobNow(t, a, next.ID, "queued")
		time.Sleep(4 * time.Second)
		partial := jobNow(t, a, receipt.ID, "running")
		if partial.Items[0].Outcome != "done" || partial.Items[1].Outcome != "pending" {
			t.Fatal("没有按条推进")
		}
		time.Sleep(7 * time.Second)
		final := jobNow(t, a, receipt.ID, "completed")
		want := []Item{{Outcome: "done"}, {Outcome: "reused", Reason: "duplicate"}, {Outcome: "failed", Reason: "invalid"}}
		if !reflect.DeepEqual(final.Items, want) || final.Revision != running.Revision+3 {
			t.Fatal("逐项预检结果不符")
		}
		jobNow(t, a, next.ID, "completed")
		again, err := a.Submit(t.Context(), DemoCommand{RequestKey: demoKey, Slow: true})
		if err != nil || !reflect.DeepEqual(again, final) {
			t.Fatal("重交终态任务改动了结果")
		}
		time.Sleep(time.Minute)
		if got := jobNow(t, a, receipt.ID, "completed"); !reflect.DeepEqual(got, final) {
			t.Fatal("重扫重复执行了已结束任务")
		}
	})
}

func TestRestartAtPendingItem(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		a := openApp(t, dir)
		receipt := submitDemo(t, a, demoKey, true)
		stop := runWorker(t, a)
		time.Sleep(4 * time.Second)
		before := jobNow(t, a, receipt.ID, "running")
		stop()
		if j, err := a.Submit(t.Context(), DemoCommand{RequestKey: secondKey}); !errors.Is(err, ErrStopped) || j.ID != "" {
			t.Fatal("停服后仍接单")
		}
		if got := jobNow(t, a, receipt.ID, "running"); !reflect.DeepEqual(before, got) {
			t.Fatal("停服多执行了一项")
		}
		closeApp(t, a)

		restarted := openApp(t, dir)
		defer closeApp(t, restarted)
		// 新进程没有旧进程内存中的通知，必须从签收文件发现未完成项。
		finish := runWorker(t, restarted)
		defer finish()
		time.Sleep(7 * time.Second)
		done := jobNow(t, restarted, receipt.ID, "completed")
		if done.Revision != before.Revision+2 || done.Items[0] != before.Items[0] {
			t.Fatal("重启重做已确认步骤")
		}
	})
}

func TestImpossibleProgressIsolated(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	receipt := submitDemo(t, a, demoKey, false)
	r, _, err := a.load(receipt.ID)
	if err != nil {
		t.Fatal(err)
	}
	// 声称首项已复用但没有任何先前的成功项。即使外层校验完整，也不能从虚构进度继续。
	r.State = "running"
	r.Items[0] = Item{Outcome: "reused", Reason: "duplicate"}
	if _, err := a.save(r, receipt.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := a.GetJob(receipt.ID); !errors.Is(err, ErrIsolated) {
		t.Fatal("接受了不可能的进度")
	}
}

func TestMissingClaimDoesNotStopHealthyJobs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		a := openApp(t, dir)
		defer closeApp(t, a)
		broken := submitDemo(t, a, demoKey, true)
		stop := runWorker(t, a)
		defer stop()
		jobNow(t, a, broken.ID, "running")
		healthy := submitDemo(t, a, secondKey, false)
		if err := os.Rename(filepath.Join(dir, "private", "tasks", broken.ID), filepath.Join(dir, "unavailable")); err != nil {
			t.Fatal(err)
		}
		time.Sleep(4 * time.Second)
		jobNow(t, a, healthy.ID, "completed")
		if _, err := a.GetJob(broken.ID); !errors.Is(err, ErrNotFound) {
			t.Fatal("凭内存补建了消失的签收记录")
		}
	})
}

// 通知只是一条唤醒线索。不唤醒仍应在下一次扫描中发现已经落盘的签收。
func TestRecoverWithoutNotification(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := openApp(t, t.TempDir())
		defer closeApp(t, a)
		stop := runWorker(t, a)
		defer stop()
		// 合成缺失通知的边界，在同一数据根签收，但未将通知交给正在运行的循环。
		receipt := submitDemo(t, New(a.data), demoKey, false)
		jobNow(t, a, receipt.ID, "queued")
		time.Sleep(21 * time.Second)
		jobNow(t, a, receipt.ID, "completed")
	})
}
