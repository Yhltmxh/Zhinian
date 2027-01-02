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

func TestModelApprovalWaitsForBackup(t *testing.T) {
	ctx, vault, target := t.Context(), t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "合成编号.md"), []byte(dictionaryNote), 0600); err != nil {
		t.Fatal(err)
	}
	a := openBackupApp(t, t.TempDir(), vault, target)
	defer closeApp(t, a)
	defer a.Stop()
	c := chooseBackup(t, a, "1", "2")
	dir := panelForTest(t, a).Vault
	notes, err := a.ListIMENotes(ctx, IMENoteList{ID: dir.ID, Read: dir.Grant})
	if err != nil || len(notes.Items) != 1 {
		t.Fatal("无法核实合成笔记", err)
	}
	f := noteCase{a: a, note: IMENote{Note: notes.Items[0].ID, Read: dir.Grant}}
	q := f.choose(t)
	if _, err := a.SetModelSettings(ctx, modelChange()); err != nil {
		t.Fatal(err)
	}
	v, err := a.PreviewModel(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	cmd := modelDecision(t, a, q, v)
	c.Decision = decide(t, a, "2")
	j := backupOnce(t, a, c)
	before, err := a.policy.Head()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.PreviewModel(ctx, q); !errors.Is(err, ErrBackingUp) {
		t.Fatal("备份期间仍预览", err)
	}
	if err := a.ConfirmDelivery(ctx, v); !errors.Is(err, ErrBackingUp) {
		t.Fatal("备份期间仍交付", err)
	}
	if _, err := a.ApproveModel(ctx, cmd); !errors.Is(err, ErrBackingUp) {
		t.Fatal("备份期间仍受理模拟批准", err)
	}
	if after, err := a.policy.Head(); err != nil || before != after {
		t.Fatal("被拒的模拟批准改变了许可", err)
	}
	if err := a.runBackup(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "ZhinianBackups", j.ID+".zip")); err != nil {
		t.Fatal("批准尝试妨碍备份", err)
	}
	if _, err := a.ApproveModel(ctx, cmd); !errors.Is(err, ErrConflict) {
		t.Fatal("备份后仍沿用之前的预览", err)
	}
	fresh, err := a.PreviewModel(ctx, q)
	if err != nil || fresh.Approved != "" || fresh.Recorded != "" {
		t.Fatal("未能在备份结束后重新预览", err)
	}
	if _, err := a.ApproveModel(ctx, modelDecision(t, a, q, fresh)); err != nil {
		t.Fatal("新预览无法批准", err)
	}
}
