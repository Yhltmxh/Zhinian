package model

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

func open(t *testing.T, path string) *local.Data {
	t.Helper()
	d, err := local.OpenData(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Error(err)
		}
	})
	return d
}

// 重启前后是同一用例的两个步骤。离开每一步时先归还实例锁。
func withModelData(t *testing.T, path string, step func(*local.Data)) {
	t.Helper()
	d, err := local.OpenData(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := d.Close(); err != nil {
			t.Error(err)
		}
	}()
	step(d)
}

func command() Change {
	special := sampleProfile()
	special.Name = "words-v2"
	return Change{RequestKey: strings.Repeat("a", 32), Profiles: Profiles{Global: sampleProfile(), Dictionary: &special}}
}

func TestSettingsReopen(t *testing.T) {
	path := t.TempDir()
	c := command()
	for i := 0; i < 2; i++ {
		withModelData(t, path, func(d *local.Data) {
			got, err := Load(d)
			if i == 0 {
				if err != nil || got.Revision != 0 || got.Profiles != nil {
					t.Fatal("空实例已配置", err)
				}
				if _, err := os.Stat(filepath.Join(path, "private", "settings")); !os.IsNotExist(err) {
					t.Fatal("只读查询创建文件")
				}
				got, err = Save(t.Context(), d, c)
			}
			if err != nil || got.Revision != 1 || got.Profiles == nil || got.Profiles.Global != c.Profiles.Global || got.Profiles.Dictionary == nil || *got.Profiles.Dictionary != *c.Profiles.Dictionary {
				t.Fatal("未保存完整模型选择", err)
			}
			if _, err := os.Stat(filepath.Join(path, "private", "attempts")); !os.IsNotExist(err) {
				t.Fatal("保存设置登记了请求")
			}
		})
	}
}

func TestModelChanges(t *testing.T) {
	d := open(t, t.TempDir())
	c := command()
	if _, err := Save(t.Context(), d, c); err != nil {
		t.Fatal(err)
	}
	if v, err := Save(t.Context(), d, c); err != nil || v.Revision != 1 {
		t.Fatal("重交未返回同一代", err)
	}
	bad := command()
	bad.Profiles.Dictionary.OutputTokens++
	if _, err := Save(t.Context(), d, bad); err != ErrConflict {
		t.Fatal("同键改参", err)
	}
	next := command()
	next.RequestKey = strings.Repeat("b", 32)
	next.Profiles.Dictionary = nil
	if _, err := Save(t.Context(), d, next); err != ErrConflict {
		t.Fatal("两页使用同一旧修订", err)
	}
	next.ExpectedRevision = 1
	if v, err := Save(t.Context(), d, next); err != nil || v.Revision != 2 || v.Profiles.Dictionary != nil {
		t.Fatal("不能恢复沿用默认", err)
	}
	if _, err := Save(t.Context(), d, c); err != ErrConflict {
		t.Fatal("旧页覆盖最新配置", err)
	}
}

func TestRejectBrokenSettings(t *testing.T) {
	for _, bad := range []string{`{"schema":2}`, `{"schema":1}`, `{"schema":1,"credential":"synthetic"}`} {
		d := open(t, t.TempDir())
		if _, err := d.SaveSnapshot("settings", "models", 0, []byte(bad)); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(d); err != ErrStorage {
			t.Fatal("不完整的设置被当作可用", err)
		}
		if _, err := Save(t.Context(), d, command()); err != ErrStorage {
			t.Fatal("未阻止覆盖", err)
		}
	}
}

func TestNoSaveIfInvalidOrCancelled(t *testing.T) {
	d := open(t, t.TempDir())
	c := command()
	c.RequestKey = ""
	if _, err := Save(t.Context(), d, c); err != ErrInvalid {
		t.Fatal("无键也接受", err)
	}
	c = command()
	c.Profiles.Dictionary.Endpoint = "https://demo.invalid/?key=synthetic"
	if _, err := Save(t.Context(), d, c); err != ErrInvalid {
		t.Fatal("含参数端点落盘", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Save(ctx, d, command()); err != context.Canceled {
		t.Fatal("取消后继续保存", err)
	}
	if v, err := Load(d); err != nil || v.Revision != 0 {
		t.Fatal("拒绝路径写入了设置")
	}
}

func TestConcurrentModelSettings(t *testing.T) {
	d := open(t, t.TempDir())
	ready := make(chan struct{})
	done := make(chan error, 2)
	for _, key := range []string{"a", "b"} {
		c := command()
		c.RequestKey = strings.Repeat(key, 32)
		c.Profiles.Global.Account = "demo-" + key
		go func() { <-ready; _, err := Save(t.Context(), d, c); done <- err }()
	}
	close(ready)
	first, second := <-done, <-done
	if !(first == nil && second == ErrConflict || second == nil && first == ErrConflict) {
		t.Fatal("同一修订的两个写入没有互斥", first, second)
	}
}
