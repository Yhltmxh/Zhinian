package app

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

const cancelKey = "11bc4331bcfd32895c70830148e48069"
const stopKey = "22bc4331bcfd32895c70830148e48069"

func TestCancelPersistsBeforeNextItem(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		a := openApp(t, dir)
		j := submitDemo(t, a, demoKey, true)
		stop := runWorker(t, a)
		time.Sleep(4 * time.Second)
		active := jobNow(t, a, j.ID, "running")
		next := submitDemo(t, a, secondKey, false)
		cmd := CancelCommand{RequestKey: cancelKey, ExpectedRevision: active.Revision, All: true}
		got, err := a.Cancel(t.Context(), j.ID, cmd)
		want := []Item{{Outcome: "done"}, {Outcome: "skipped", Reason: "cancelled"}, {Outcome: "skipped", Reason: "cancelled"}}
		if err != nil || got.State != "cancelled" || !reflect.DeepEqual(got.Items, want) || got.Revision != active.Revision+1 {
			t.Fatalf("取消没有保留第一项并停止剩余项 %v", err)
		}
		// 本项还有两秒演示延迟。中断后应能立刻领取并处理下一任务。
		jobNow(t, a, next.ID, "completed")
		stop()
		closeApp(t, a)

		restart := openApp(t, dir)
		defer closeApp(t, restart)
		finish := runWorker(t, restart)
		defer finish()
		time.Sleep(time.Minute)
		again, err := restart.Cancel(t.Context(), j.ID, cmd)
		if err != nil || !reflect.DeepEqual(got, again) {
			t.Fatal("重启后未复用原取消回执", err)
		}
		cmd.RequestKey = stopKey
		cmd.ExpectedRevision = got.Revision
		if _, err := restart.Cancel(t.Context(), j.ID, cmd); !errors.Is(err, ErrConflict) {
			t.Fatal("已终止的任务仍然可以再次取消")
		}
	})
}

func TestSkipOneAndRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := openApp(t, t.TempDir())
		defer closeApp(t, a)
		j := submitDemo(t, a, demoKey, true)
		cmd := CancelCommand{RequestKey: cancelKey, ExpectedRevision: j.Revision, Item: 3}
		got, err := a.Cancel(t.Context(), j.ID, cmd)
		if err != nil || got.State != "queued" || got.Items[2].Outcome != "skipped" {
			t.Fatal("尚未领取时不能跳过单项", err)
		}
		stop := runWorker(t, a)
		defer stop()
		time.Sleep(time.Second)
		active := jobNow(t, a, j.ID, "running")
		first := CancelCommand{RequestKey: stopKey, ExpectedRevision: active.Revision, Item: 1}
		if _, err := a.Cancel(t.Context(), j.ID, first); err != nil {
			t.Fatal(err)
		}
		time.Sleep(4 * time.Second)
		final := jobNow(t, a, j.ID, "completed")
		if final.Items[0].Outcome != "skipped" || final.Items[1].Outcome != "done" || final.Items[2].Outcome != "skipped" {
			t.Fatal("取消了首项，第二份相同输入应作为首份有效结果")
		}
		again, err := a.Cancel(t.Context(), j.ID, cmd)
		if err != nil || !reflect.DeepEqual(again, final) {
			t.Fatal("原键重交未返回最新进度", err)
		}
	})
}

func TestCancelRequiresDecisionAndCurrentRevision(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	j := submitDemo(t, a, demoKey, true)
	for _, bad := range []CancelCommand{
		{ExpectedRevision: 1, All: true}, {RequestKey: cancelKey, All: true}, {RequestKey: cancelKey, ExpectedRevision: 1},
		{RequestKey: cancelKey, ExpectedRevision: 1, Item: -1}, {RequestKey: cancelKey, ExpectedRevision: 1, Item: 4},
		{RequestKey: cancelKey, ExpectedRevision: 1, Item: 1, All: true},
	} {
		if _, err := a.Cancel(t.Context(), j.ID, bad); !errors.Is(err, ErrInvalid) {
			t.Fatal("没有拒绝模糊或无效的取消指令", err)
		}
	}
	cmd := CancelCommand{RequestKey: cancelKey, ExpectedRevision: 1, Item: 1}
	ctx, disconnect := context.WithCancel(t.Context())
	disconnect()
	if _, err := a.Cancel(ctx, j.ID, cmd); !errors.Is(err, context.Canceled) {
		t.Fatal("接收前已断连仍取消", err)
	}
	cancelled, err := a.Cancel(t.Context(), j.ID, cmd)
	if err != nil || cancelled.Revision != 2 {
		t.Fatal("取消决定未保存", err)
	}
	for _, conflict := range []CancelCommand{
		{RequestKey: cancelKey, ExpectedRevision: 2, Item: 2}, {RequestKey: cancelKey, ExpectedRevision: 1, Item: 2},
		{RequestKey: stopKey, ExpectedRevision: 1, All: true}, {RequestKey: stopKey, ExpectedRevision: 2, Item: 1},
	} {
		if j, err := a.Cancel(t.Context(), j.ID, conflict); !errors.Is(err, ErrConflict) || j.ID != "" {
			t.Fatal("同键异参、旧修订或已处理项仍能取消", err)
		}
	}
	if got, err := a.GetJob(j.ID); err != nil || !reflect.DeepEqual(got, cancelled) {
		t.Fatal("拒绝改变了结果")
	}
	a.Stop()
	if _, err := a.Cancel(t.Context(), j.ID, cmd); !errors.Is(err, ErrStopped) {
		t.Fatal("停服仍在接收取消命令")
	}
}

func TestCancelAndLateResult(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	j := submitDemo(t, a, demoKey, true)
	r, _, err := a.load(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	r.State = "running"
	active, err := a.save(r, j.Revision)
	if err != nil {
		t.Fatal(err)
	}
	cmd := CancelCommand{RequestKey: cancelKey, ExpectedRevision: active.Revision, Item: 1}
	after, err := a.Cancel(t.Context(), j.ID, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.complete(t.Context(), j.ID, r.Hash, 0, Item{Outcome: "done"}); err != nil {
		t.Fatal("迟到结果中断了其他任务", err)
	}
	if got, err := a.GetJob(j.ID); err != nil || !reflect.DeepEqual(got, after) {
		t.Fatal("迟到结果覆盖了取消回执")
	}
}

func TestCancelOnlyItsOwnWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := openApp(t, t.TempDir())
		defer closeApp(t, a)
		one := submitDemo(t, a, demoKey, true)
		stop := runWorker(t, a)
		defer stop()
		time.Sleep(2 * time.Second)
		active := jobNow(t, a, one.ID, "running")
		two := submitDemo(t, a, secondKey, true)
		cmd := CancelCommand{RequestKey: cancelKey, ExpectedRevision: two.Revision, All: true}
		if got, err := a.Cancel(t.Context(), two.ID, cmd); err != nil || got.State != "cancelled" {
			t.Fatal("排队任务未停", err)
		}
		// 当前步骤不能重新计时。两秒后取消其他工作，首项仍应在第三秒完成。
		cmd = CancelCommand{RequestKey: stopKey, ExpectedRevision: active.Revision, Item: 3}
		if _, err := a.Cancel(t.Context(), one.ID, cmd); err != nil {
			t.Fatal(err)
		}
		time.Sleep(1500 * time.Millisecond)
		partial := jobNow(t, a, one.ID, "running")
		if partial.Items[0].Outcome != "done" {
			t.Fatal("取消其他项干扰了在途工作")
		}
		cmd = CancelCommand{RequestKey: cancelKey, ExpectedRevision: partial.Revision, Item: 2}
		if _, err := a.Cancel(t.Context(), one.ID, cmd); err != nil {
			t.Fatal(err)
		}
		last := jobNow(t, a, one.ID, "completed")
		if last.Items[0].Outcome != "done" || last.Items[1].Outcome != "skipped" || last.Items[2].Outcome != "skipped" {
			t.Fatal("最后一条被跳过时丢失进度")
		}
		jobNow(t, a, two.ID, "cancelled")
	})
}

func TestCancelReceiptRequired(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	j := submitDemo(t, a, demoKey, true)
	r, _, err := a.load(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	r.Items[1] = Item{Outcome: "skipped", Reason: "cancelled"}
	// 记录封装有效，但取消决定缺失，不能当作可靠进度。
	if _, err := a.save(r, j.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := a.GetJob(j.ID); !errors.Is(err, ErrIsolated) {
		t.Fatal("跳过步骤无回执仍可执行")
	}
	if got, err := a.Cancel(t.Context(), j.ID, CancelCommand{RequestKey: cancelKey, ExpectedRevision: 2, All: true}); !errors.Is(err, ErrIsolated) || got.ID != "" {
		t.Fatal("取消掩盖了进度损坏")
	}
}

func TestImpossibleReceiptsCannotBeOverwritten(t *testing.T) {
	for _, rev := range []uint64{2, 99} {
		a := openApp(t, t.TempDir())
		j := submitDemo(t, a, demoKey, false)
		r, _, err := a.load(j.ID)
		if err != nil {
			t.Fatal(err)
		}
		r.Items[2] = Item{Outcome: "skipped", Reason: "cancelled"}
		r.Cancellations = []CancelCommand{{RequestKey: cancelKey, Item: 3, ExpectedRevision: rev}}
		if _, err := a.save(r, 1); err != nil {
			t.Fatal(err)
		}
		if _, err := a.GetJob(j.ID); !errors.Is(err, ErrIsolated) {
			t.Error("接受了当前或未来修订上的取消回执")
		}
		if _, err := a.Cancel(t.Context(), j.ID, CancelCommand{RequestKey: stopKey, All: true, ExpectedRevision: 2}); !errors.Is(err, ErrIsolated) {
			t.Error("错误进度仍能被修改")
		}
		if s, err := a.data.ReadSnapshot("tasks", j.ID); err != nil || s.Revision != 2 {
			t.Error("覆盖了待查原件")
		}
		closeApp(t, a)
	}
}

func TestImpossibleDemoResultIsolated(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	j := submitDemo(t, a, demoKey, false)
	r, _, err := a.load(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	r.State = "running"
	for revision := uint64(1); revision <= 3; revision++ {
		if revision > 1 {
			r.Items[revision-2] = Item{Outcome: "done"}
		}
		if _, err := a.save(r, revision); err != nil {
			t.Fatal(err)
		}
	}
	// 前两份输入完全相同，且第一份未取消。第二份不可能也成为首次有效项。
	if _, err := a.GetJob(j.ID); !errors.Is(err, ErrIsolated) {
		t.Fatal("相同记录两次初次通过")
	}
}
