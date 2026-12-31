package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/model"
)

func modelChange() ModelChange {
	return ModelChange{RequestKey: demoKey, Profiles: model.Profiles{Global: model.Profile{
		Provider: "测试平台", Account: "demo-account", Endpoint: "https://example.invalid/v1/chat/completions", Protocol: "chat-completions", Name: "demo-v1", ContextTokens: 8192, OutputTokens: 512,
	}}}
}

func TestModelSettingsDoNotGrantOrSchedule(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	ctx := t.Context()
	before, err := a.Permissions()
	if err != nil {
		t.Fatal(err)
	}
	if first, err := a.ModelSettings(ctx); err != nil || first.Profiles != nil || first.Revision != 0 {
		t.Fatal("初次读取设置应为空", err)
	}
	c := modelChange()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := a.SetModelSettings(cancelled, c); !errors.Is(err, context.Canceled) {
		t.Fatal("取消后不能保存", err)
	}
	invalid := c
	invalid.Profiles.Global.OutputTokens = 0
	if _, err := a.SetModelSettings(ctx, invalid); !errors.Is(err, ErrInvalid) {
		t.Fatal("未拦截无效配置", err)
	}
	for range 2 {
		if got, err := a.SetModelSettings(ctx, c); err != nil || got.Revision != 1 || got.Profiles == nil || got.Profiles.Global != c.Profiles.Global {
			t.Fatal("同一设置应保存一次", err)
		}
	}
	c.RequestKey = secondKey
	if _, err := a.SetModelSettings(ctx, c); !errors.Is(err, ErrConflict) {
		t.Fatal("接受了旧修订", err)
	}
	after, err := a.Permissions()
	if err != nil || before.Head != after.Head {
		t.Fatal("模型设置影响了权限")
	}
	if jobs, err := a.Jobs(); err != nil || len(jobs.Jobs) != 0 {
		t.Fatal("模型设置产生了任务")
	}
	a.Stop()
	if _, err := a.ModelSettings(ctx); !errors.Is(err, ErrStopped) {
		t.Fatal("停止后仍可读模型设置")
	}
	if _, err := a.SetModelSettings(ctx, c); !errors.Is(err, ErrStopped) {
		t.Fatal("停止后仍可修改模型设置")
	}
}

func TestModelSettingsStayOutOfBackup(t *testing.T) {
	target := t.TempDir()
	a := openBackupApp(t, t.TempDir(), t.TempDir(), target)
	defer closeApp(t, a)
	defer a.Stop()
	if _, err := a.SetModelSettings(t.Context(), modelChange()); err != nil {
		t.Fatal(err)
	}
	j := backupOnce(t, a, chooseBackup(t, a, "1", "2"))
	if err := a.runBackup(t.Context()); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(target, "ZhinianBackups", j.ID+".zip"))
	if err != nil {
		t.Fatal("未发布测试备份")
	}
	for name, v := range readBackupPackage(t, body) {
		if strings.Contains(name, "models") || bytes.Contains(v, []byte("demo-account")) || bytes.Contains(v, []byte("example.invalid")) {
			t.Fatal("模型设置进入了手动备份")
		}
	}
}
