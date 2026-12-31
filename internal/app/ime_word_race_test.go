package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// imeReadingContext 在第一次进入任务锁内的清单读取时通知测试。
// 它不暂停工作，真正的交错由单篇定位锁和任务锁控制。
type imeReadingContext struct {
	context.Context
	once    sync.Once
	entered chan struct{}
}

func (c *imeReadingContext) Err() error {
	c.once.Do(func() { close(c.entered) })
	return c.Context.Err()
}

// 先让各调用都在任务锁内查完原回执，再一起放行来源核对。无须依赖磁盘耗时。
func inWordRead(t *testing.T, a *App, count int, run func(context.Context) error, between func()) {
	t.Helper()
	a.imePin.Lock()
	locked := true
	defer func() {
		if locked {
			a.imePin.Unlock()
		}
	}()
	done := make(chan error, count)
	for range count {
		ctx := &imeReadingContext{Context: t.Context(), entered: make(chan struct{})}
		go func() { done <- run(ctx) }()
		select {
		case <-ctx.entered:
		case err := <-done:
			t.Fatal("核对原件前已退出", err)
		case <-time.After(10 * time.Second):
			t.Fatal("未进入清单核对")
		}
		// 再次取得任务锁，确保上一个请求已放锁等待读取笔记。
		a.mu.Lock()
		a.mu.Unlock()
	}
	if between != nil {
		between()
	}
	a.imePin.Unlock()
	locked = false
	for range count {
		if err := <-done; err != nil {
			t.Error("核对期间并发操作失败", err)
		}
	}
}

func TestIMEWordSimultaneous(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	_, rows := chosenTrial(t, f, "sample")
	cmd := acceptRows(t, a, f.base, rows)
	receipts := make(chan IMESaved, 2)
	inWordRead(t, a, 2, func(ctx context.Context) error {
		r, err := a.SaveIME(ctx, cmd)
		receipts <- r
		return err
	}, nil)
	first, second := <-receipts, <-receipts
	if first != second || first.Version != 2 {
		t.Error("同键保存未返回相同回执")
	}
	if h, err := a.ListIME(ctx); err != nil || h.Revision != 2 {
		t.Fatal("并发保存版本数错误", err)
	}
	ref := allowVersion(t, a, 2)
	_, publish := exportOffer(t, a, exportQuery(t, a, ref, "first", ""))
	jobs := make(chan IMEExportJob, 2)
	inWordRead(t, a, 2, func(ctx context.Context) error {
		r, err := a.SubmitIMEExport(ctx, publish)
		jobs <- r
		return err
	}, nil)
	one, two := <-jobs, <-jobs
	if one != two || one.ID != publish.id() || len(exportPanel(t, a).Jobs) != 1 {
		t.Error("同键导出未返回唯一签收")
	}
}

func TestIMEWordSettleCancel(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	_, rows := chosenTrial(t, f, "sample")
	commitRows(t, a, acceptRows(t, a, f.base, rows))
	ref := allowVersion(t, a, 2)
	_, cmd := exportOffer(t, a, exportQuery(t, a, ref, "first", ""))
	j := queueExport(t, a, cmd)
	w, err := a.startIMEExport(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer w.done()
	if err = w.stage(); err != nil {
		t.Fatal(err)
	}
	inWordRead(t, a, 1, func(ctx context.Context) error {
		return a.settleIME(ctx, j.ID, ErrStopped)
	}, func() {
		r, err := a.CancelIMEExport(ctx, IMEExportCancel{ID: j.ID, Grant: j.Grant})
		if err != nil || !r.Stopping {
			t.Fatal("未收到在途取消", err)
		}
	})
	if p := exportPanel(t, a); len(p.Jobs) != 1 || p.Jobs[0].State != "cancelled" {
		t.Fatal("过期进度写入了暂停证据，无法按取消核账")
	}
	expectEmptyIME(t, f.target)
}

func TestIMEWordReleasedIntent(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	_, rows := chosenTrial(t, f, "sample")
	commitRows(t, a, acceptRows(t, a, f.base, rows))
	ref := allowVersion(t, a, 2)
	_, cmd := exportOffer(t, a, exportQuery(t, a, ref, "first", ""))
	j := queueExport(t, a, cmd)
	w, err := a.startIMEExport(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer w.done()
	if err = w.stage(); err != nil {
		t.Fatal(err)
	}
	i, err := w.intent()
	if err != nil {
		t.Fatal(err)
	}
	i.release()
	if err = i.move(ctx); err == nil {
		t.Error("已释放原件仍能接管发布")
	}
	if _, err = os.Stat(filepath.Join(f.target, j.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("非授权成品落盘")
	}
}
