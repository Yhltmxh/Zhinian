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

func firstIntent() intent {
	return intent{Job: id("1"), Step: "dictionary.suggest", Scope: id("2"), Approval: "G" + id("3"), Recipient: id("4"), Model: "offline-test", Request: id("5"), Result: id("6"), Evidence: []string{id("7"), id("8")}}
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
				a, ok, err := prepare(t.Context(), d, cmd)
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
		a, fresh, err := prepare(t.Context(), d, cmd)
		if err != nil || fresh || a.State != prepared || a.ID == "" {
			t.Fatal("丢回执后未查回", err)
		}
		changed := cmd
		changed.Step = "different.step"
		if _, _, err := prepare(t.Context(), d, changed); !errors.Is(err, ErrConflict) {
			t.Fatal("未拒绝改用途", err)
		}
		changed.Job = id("9")
		if _, _, err := prepare(t.Context(), d, changed); !errors.Is(err, ErrConflict) {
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
		a, _, err := prepare(t.Context(), d, cmd)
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
		if _, _, err := prepare(t.Context(), d, next); !errors.Is(err, ErrPending) {
			t.Fatal("未决请求换批仍发送", err)
		}
		next.Evidence = []string{id("9")}
		b, fresh, err := prepare(t.Context(), d, next)
		if err != nil || !fresh || b.Intent.Job != next.Job {
			t.Fatal("独立轮次被误拦", err)
		}
		next.Job = id("c")
		next.Approval = "G" + id("a")
		if _, _, err := prepare(t.Context(), d, next); !errors.Is(err, ErrPending) {
			t.Fatal("重复在途", err)
		}
		b.State = notSent
		b, err = updateAttempt(d, b)
		if err != nil {
			t.Fatal(err)
		}
		if _, created, err := prepare(t.Context(), d, next); err != nil || !created {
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
	if _, _, err := prepare(ctx, d, c); err != context.Canceled {
		t.Fatal("取消后继续", err)
	}
	bad := c
	bad.Evidence = nil
	if _, _, err := prepare(t.Context(), d, bad); err != ErrInvalid {
		t.Fatal("缺依据", err)
	}
	if ids, err := d.SnapshotIDs("attempts"); err != nil || len(ids) != 0 {
		t.Fatal("拒绝前已写入")
	}
	a, _, err := prepare(t.Context(), d, c)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "private", "attempts", a.ID, "1.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	c.Job = id("c")
	c.Approval = "G" + id("d")
	if _, _, err := prepare(t.Context(), d, c); !errors.Is(err, ErrStorage) {
		t.Fatal("损坏后按空记录处理", err)
	}
}
