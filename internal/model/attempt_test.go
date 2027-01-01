package model

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

func id(s string) string { return strings.Repeat(s, 64) }

// 账本单测没有业务模块。不能凭已撤下的隔离回答证明结果仍在。
func prepare(ctx context.Context, d *local.Data, c intent, grant permission) (attempt, bool, error) {
	return (Request{}).prepare(ctx, d, c, grant)
}

func firstIntent() intent {
	return intent{Job: id("1"), Step: "dictionary.suggest", Scope: id("2"), Approval: "G" + id("3"), Recipient: id("4"), Service: id("f"), Model: "offline-test", Request: id("5"), Result: id("6"), Evidence: []string{id("7"), id("8")}}
}

func TestAttemptAtomicReplay(t *testing.T) {
	path := t.TempDir()
	cmd := firstIntent()
	withModelData(t, path, func(d *local.Data) {
		var wg sync.WaitGroup
		var saved [2]attempt
		var created [2]bool
		for i := range saved {
			wg.Go(func() {
				a, ok, err := prepare(t.Context(), d, cmd, fixtureGrant(cmd))
				if err != nil {
					t.Error(err)
				}
				saved[i], created[i] = a, ok
			})
		}
		wg.Wait()
		if created[0] == created[1] || saved[0].ID == "" || saved[0].ID != saved[1].ID || saved[0].State != prepared {
			t.Fatal("并发登记没有复用原尝试")
		}
		// 临时引用不能在登记后反向改变已核准的范围。
		saved[0].Intent.Evidence[0] = id("f")
		if cmd.Evidence[0] != id("7") {
			t.Fatal("共享了调用者的引用")
		}
	})
	withModelData(t, path, func(d *local.Data) {
		a, fresh, err := prepare(t.Context(), d, cmd, fixtureGrant(cmd))
		if err != nil || fresh || a.State != prepared || a.ID == "" {
			t.Fatal("丢回执后未查回", err)
		}
		changed := cmd
		changed.Step = "different.step"
		if _, _, err := prepare(t.Context(), d, changed, fixtureGrant(changed)); !errors.Is(err, ErrConflict) {
			t.Fatal("未拒绝改用途", err)
		}
		changed.Job = id("9")
		if _, _, err := prepare(t.Context(), d, changed, fixtureGrant(changed)); !errors.Is(err, ErrConflict) {
			t.Fatal("同一批准被跨用", err)
		}
		ids, err := d.SnapshotIDs("attempts")
		if err != nil || len(ids) != 1 || ids[0] != a.ID {
			t.Fatal("尝试记录数不符", err)
		}
	})
}

func TestAttemptOverlapAndSeparation(t *testing.T) {
	path := t.TempDir()
	cmd := firstIntent()
	withModelData(t, path, func(d *local.Data) {
		a, _, err := prepare(t.Context(), d, cmd, fixtureGrant(cmd))
		if err != nil {
			t.Fatal(err)
		}
		for _, state := range []string{sending, unknown} {
			a.State = state
			a, err = updateAttempt(d, a)
			if err != nil {
				t.Fatal(err)
			}
		}
	})
	withModelData(t, path, func(d *local.Data) {
		next := cmd
		next.Job = id("a")
		next.Approval = "G" + id("b")
		next.Request = id("c")
		next.Recipient = id("d")
		next.Model = "other"
		next.Result = id("e")
		next.Scope = id("f")
		next.Evidence = []string{id("9"), id("8")}
		if _, _, err := prepare(t.Context(), d, next, fixtureGrant(next)); !errors.Is(err, ErrPending) {
			t.Fatal("未决请求换批仍发送", err)
		}
		next.Evidence = []string{id("9")}
		b, fresh, err := prepare(t.Context(), d, next, fixtureGrant(next))
		if err != nil || !fresh || b.Intent.Job != next.Job {
			t.Fatal("独立轮次被误拦", err)
		}
		next.Job = id("c")
		next.Approval = "G" + id("a")
		if _, _, err := prepare(t.Context(), d, next, fixtureGrant(next)); !errors.Is(err, ErrPending) {
			t.Fatal("重复在途", err)
		}
		b.State = notSent
		b, err = updateAttempt(d, b)
		if err != nil {
			t.Fatal(err)
		}
		if _, created, err := prepare(t.Context(), d, next, fixtureGrant(next)); err != nil || !created {
			t.Fatal("证实未发并另批后仍不能继续", err)
		}
		b.State = sending
		if _, err = updateAttempt(d, b); !errors.Is(err, ErrConflict) {
			t.Fatal("已结束的尝试被复活", err)
		}
	})
}

func TestAttemptRejectDamagedAndCancelled(t *testing.T) {
	path := t.TempDir()
	d := open(t, path)
	c := firstIntent()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := prepare(ctx, d, c, fixtureGrant(c)); err != context.Canceled {
		t.Fatal("取消后继续", err)
	}
	bad := c
	bad.Evidence = nil
	if _, _, err := prepare(t.Context(), d, bad, fixtureGrant(bad)); err != ErrInvalid {
		t.Fatal("缺依据", err)
	}
	if ids, err := d.SnapshotIDs("attempts"); err != nil || len(ids) != 0 {
		t.Fatal("拒绝前已写入")
	}
	a, _, err := prepare(t.Context(), d, c, fixtureGrant(c))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "private", "attempts", a.ID, "1.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	c.Job = id("c")
	c.Approval = "G" + id("d")
	if _, _, err := prepare(t.Context(), d, c, fixtureGrant(c)); !errors.Is(err, ErrStorage) {
		t.Fatal("损坏后按空记录处理", err)
	}
}

// 用同一份合成批准先试错用，再交原命令。不能因先登记了正确任务才偶然拦住。
func TestFirstAttemptRequiresItsOwnApproval(t *testing.T) {
	approved := firstIntent()
	for i, change := range []func(*intent){
		func(c *intent) { c.Step = "other.step" }, func(c *intent) { c.Job = id("9") },
		func(c *intent) { c.Model = "other" },
		func(c *intent) { c.Recipient = id("9") }, func(c *intent) { c.Scope = id("9") }, func(c *intent) { c.Approval = "G" + id("9") },
	} {
		d := open(t, t.TempDir())
		bad := approved
		change(&bad)
		if _, ok, err := prepare(t.Context(), d, bad, fixtureGrant(approved)); ok || err != ErrConflict {
			t.Errorf("首次错配 %d 仍登记", i)
		}
		if ids, _ := d.SnapshotIDs("attempts"); len(ids) != 0 {
			t.Fatal("串用批准已落盘")
		}
		if _, ok, err := prepare(t.Context(), d, approved, fixtureGrant(approved)); !ok || err != nil {
			t.Fatal("原批准失效", err)
		}
	}
}

func TestSendingDoesNotProveNotSent(t *testing.T) {
	path := t.TempDir()
	c := firstIntent()
	withModelData(t, path, func(d *local.Data) {
		a, _, err := prepare(t.Context(), d, c, fixtureGrant(c))
		if err != nil {
			t.Fatal(err)
		}
		a.State = sending
		if _, err = updateAttempt(d, a); err != nil {
			t.Fatal(err)
		}
	})
	withModelData(t, path, func(d *local.Data) {
		a, _, err := prepare(t.Context(), d, c, fixtureGrant(c))
		if err != nil {
			t.Fatal(err)
		}
		a.State = notSent
		if _, err = updateAttempt(d, a); err != ErrConflict {
			t.Fatal("重启推断未发", err)
		}
	})
}

func TestDifferentAttemptsRaceForStep(t *testing.T) {
	d := open(t, t.TempDir())
	c := firstIntent()
	other := c
	other.Job = id("9")
	other.Approval = "G" + id("a")
	var wg sync.WaitGroup
	var result [2]error
	for i, cmd := range []intent{c, other} {
		wg.Go(func() { _, _, result[i] = prepare(t.Context(), d, cmd, fixtureGrant(cmd)) })
	}
	wg.Wait()
	if !(result[0] == nil && result[1] == ErrPending || result[1] == nil && result[0] == ErrPending) {
		t.Fatal("不同批准并发争用同一步骤", result)
	}
	if ids, _ := d.SnapshotIDs("attempts"); len(ids) != 1 {
		t.Fatal("在途重复")
	}
}

// 用独立副本模拟策略提供的已核准用途，未提供派发入口。
func fixtureGrant(c intent) permission {
	return permission{c.Job, c.Approval, c.Step, c.Scope, c.Recipient, c.Model, c.Retry}
}
