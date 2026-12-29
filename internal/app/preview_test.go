package app

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func decide(t *testing.T, a *App, key string) Decision {
	t.Helper()
	current, err := a.Permissions()
	if err != nil || len(current.Head.Identity) != 64 {
		t.Fatal("无法读取授权状态", err)
	}
	return Decision{RequestKey: strings.Repeat(key, 32), ExpectedIdentity: current.Head.Identity, ExpectedRevision: current.Head.Revision}
}

func preview(t *testing.T, a *App, key string) Preview {
	t.Helper()
	p, err := a.PreviewExamples(t.Context(), decide(t, a, key))
	if err != nil || len(p.Options) != 3 || p.Duplicates != 1 || p.Invalid != 1 || p.Options[0].Messages != 4 || p.Options[0].Title != "知年 · 首批需求讨论" {
		t.Fatal("样本范围异常", err)
	}
	return p
}

func TestTemporaryExamples(t *testing.T) {
	root := t.TempDir()
	a := openApp(t, root)
	defer closeApp(t, a)
	cmd := decide(t, a, "1")
	if cmd.ExpectedRevision != 0 {
		t.Fatal("启动已有默认许可")
	}
	early := time.Now()
	p, err := a.PreviewExamples(t.Context(), cmd)
	if err != nil || len(p.Options) != 3 || p.Duplicates != 1 || p.Invalid != 1 || p.Options[0].Messages != 4 || p.Expires.Before(early.Add(14*time.Minute)) || p.Expires.After(time.Now().Add(15*time.Minute)) {
		t.Fatal("临时接收异常", err)
	}
	b, err := json.Marshal(p)
	if err != nil || strings.Contains(string(b), "预算还没定") {
		t.Fatal("预检清单返回了原话")
	}
	p.Options[0].Title = "不能影响后台"
	again, err := a.PreviewExamples(t.Context(), cmd)
	if err != nil || p.ID != again.ID || again.Options[0].Title != "知年 · 首批需求讨论" {
		t.Fatal("重交没有按原键返回临时清单", err)
	}
	current, err := a.Permissions()
	if err != nil || len(current.Grants) != 1 || current.Grants[0].ID != p.ID || current.Head.Revision != 1 {
		t.Fatal("未按原许可接收", err)
	}
	for _, sub := range []string{"sources", "vault", "private/tasks", "private/archive", "private/staging"} {
		if _, err := os.Stat(filepath.Join(root, sub)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("临时接收在库或任务留下记录", sub)
		}
	}
	revoke := RevokeCommand{Decision: decide(t, a, "2"), Grant: p.ID}
	first, err := a.Revoke(t.Context(), revoke)
	if err != nil {
		t.Fatal(err)
	}
	if next, err := a.Revoke(t.Context(), revoke); err != nil || !reflect.DeepEqual(first, next) {
		t.Fatal("重复撤销没有返回原决定", err)
	}
	if _, err := a.PreviewExamples(t.Context(), cmd); !errors.Is(err, ErrExpired) {
		t.Fatal("原键恢复了撤销的清单", err)
	}
}

func TestPreviewLostOnRestart(t *testing.T) {
	root := t.TempDir()
	var cmd Decision
	t.Run("首次接收", func(t *testing.T) {
		a := openApp(t, root)
		defer closeApp(t, a)
		defer a.Stop()
		cmd = decide(t, a, "1")
		if _, err := a.PreviewExamples(t.Context(), cmd); err != nil {
			t.Fatal(err)
		}
	})
	a := openApp(t, root)
	defer closeApp(t, a)
	if _, err := a.PreviewExamples(t.Context(), cmd); !errors.Is(err, ErrExpired) {
		t.Fatal("临时输入跨进程复用", err)
	}
	before, err := a.Permissions()
	if err != nil {
		t.Fatal(err)
	}
	newDecision := decide(t, a, "2")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.PreviewExamples(ctx, newDecision); !errors.Is(err, context.Canceled) {
		t.Fatal("已取消仍签收", err)
	}
	after, err := a.Permissions()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) || len(after.Grants) != 0 {
		t.Fatal("已取消的临时接收改变了授权")
	}
	preview(t, a, "3")
	newDecision.RequestKey = strings.Repeat("4", 32)
	if _, err := a.PreviewExamples(t.Context(), newDecision); !errors.Is(err, ErrConflict) {
		t.Fatal("复用了过期修订", err)
	}
	a.Stop()
	if _, err := a.PreviewExamples(t.Context(), decide(t, a, "5")); !errors.Is(err, ErrStopped) {
		t.Fatal("停止后还可接收", err)
	}
}

func TestExpiredSelectionsCleared(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := openApp(t, t.TempDir())
		defer closeApp(t, a)
		defer a.Stop()
		cmd := decide(t, a, "1")
		first, err := a.PreviewExamples(t.Context(), cmd)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Minute)
		another := preview(t, a, "2")
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		a.mu.Lock()
		_, old := a.previews[first.ID]
		_, current := a.previews[another.ID]
		a.mu.Unlock()
		if old || !current {
			t.Fatal("到期没有只释放原临时输入")
		}
		if _, err := a.PreviewExamples(t.Context(), cmd); !errors.Is(err, ErrExpired) {
			t.Fatal("过期后重新接收")
		}
	})
}
