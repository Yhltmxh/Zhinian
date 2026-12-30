package app

import (
	"bytes"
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

func currentMessages(t *testing.T, a *App) MessageList {
	t.Helper()
	result, err := a.Messages(t.Context())
	if err != nil || a.ConfirmDelivery(t.Context(), result) != nil {
		t.Fatal("无法交付当前消息")
	}
	return result
}

func TestMessagesFollowPausedJobAcrossRestart(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data := t.TempDir()
	original := filepath.Join(data, "private", "policy", "local")
	away := filepath.Join(data, "暂时移走的许可")
	var waiting Job
	var before MessageList
	synctest.Test(t, func(t *testing.T) {
		a := openApp(t, data)
		defer closeApp(t, a)
		j := admit(t, a, selectionCommand(t, a, preview(t, a, "1"), "2", 0))
		if err := os.Rename(original, away); err != nil {
			t.Fatal(err)
		}
		trial := submitDemo(t, a, demoKey, false)
		stop := runWorker(t, a)
		defer stop()
		waiting = jobNow(t, a, j.ID, "paused")
		jobNow(t, a, trial.ID, "completed")
		before = currentMessages(t, a)
		if before.JobsUnavailable || !before.BackupsUnavailable || len(before.Todos) != 1 ||
			before.Todos[0] != (MessageRef{j.ID, "import", "paused", waiting.Updated}) ||
			len(before.Updates) != 1 || before.Updates[0].ID != trial.ID || before.Updates[0].Event != "completed" {
			t.Fatal("权限未知时遗漏暂停任务、混入备份或误报普通消息")
		}
		b, err := json.Marshal(before)
		if err != nil || bytes.Contains(b, []byte("知年")) || bytes.Contains(b, []byte(demoKey)) {
			t.Fatal("消息带出标题或命令键")
		}
	})
	if waiting.ID == "" {
		t.FailNow()
	}
	synctest.Test(t, func(t *testing.T) {
		a := openApp(t, data)
		defer closeApp(t, a)
		stop := runWorker(t, a)
		defer stop()
		for range 2 {
			if !reflect.DeepEqual(currentMessages(t, a), before) {
				t.Fatal("重启或刷新改变了未解决的待办")
			}
		}
		if err := os.Rename(away, original); err != nil {
			t.Fatal(err)
		}
		if ready := currentMessages(t, a); ready.BackupsUnavailable || len(ready.Todos) != 1 {
			t.Fatal("恢复权限记录就擅自解除了暂停")
		}
		if j := jobNow(t, a, waiting.ID, "paused"); j.Revision != waiting.Revision {
			t.Fatal("查看消息产生了业务进度")
		}
		cmd := ResumeCommand{RequestKey: secondKey, ExpectedRevision: waiting.Revision}
		if _, err := a.Resume(t.Context(), waiting.ID, cmd); err != nil {
			t.Fatal(err)
		}
		jobNow(t, a, waiting.ID, "completed")
		after := currentMessages(t, a)
		if len(after.Todos) != 0 || len(after.Updates) != 2 || after.Updates[0].ID == after.Updates[1].ID {
			t.Fatal("问题解决后待办未撤下，或同一记录重复出现")
		}
	})
}

func TestMessagesSeparateBackupReviewAndCompletion(t *testing.T) {
	data, vault, target := t.TempDir(), t.TempDir(), t.TempDir()
	a := openBackupApp(t, data, vault, target)
	defer closeApp(t, a)
	defer a.Stop()
	before := currentMessages(t, a)
	cmd := chooseBackup(t, a, "1", "2")
	if a.ConfirmDelivery(t.Context(), before) == nil {
		t.Fatal("交付了旧许可下的消息")
	}
	j := backupOnce(t, a, cmd)
	if m := currentMessages(t, a); len(m.Todos) != 0 || len(m.Updates) != 0 {
		t.Fatal("排队误报结果")
	}
	// 用实际签收生成一份无法核对的失败回执，不写入目标目录。
	r, _, err := a.readBackup(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	r.State, r.Reason, r.Review = "failed", "verification", true
	failed, err := a.saveBackup(r, j.Revision)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		m := currentMessages(t, a)
		if len(m.Updates) != 0 || len(m.Todos) != 1 || m.Todos[0] != (MessageRef{j.ID, "backup", "review", failed.Updated}) {
			t.Fatal("备份待核对记录未按签收号唯一引用")
		}
		b, err := json.Marshal(m)
		if err != nil || bytes.Contains(b, []byte(cmd.Vault)) || bytes.Contains(b, []byte(cmd.Target)) || bytes.Contains(b, []byte(cmd.RequestKey)) {
			t.Fatal("消息暴露目录选择或命令键")
		}
	}
	if entries, err := os.ReadDir(target); err != nil || len(entries) != 0 {
		t.Fatal("浏览消息操作了备份目录")
	}
}

func TestMessagesOrderActualResultsAcrossSources(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := openBackupApp(t, t.TempDir(), t.TempDir(), t.TempDir())
		defer closeApp(t, a)
		stop := runWorker(t, a)
		defer stop()
		j := submitDemo(t, a, demoKey, false)
		jobNow(t, a, j.ID, "completed")
		time.Sleep(time.Second)
		first := backupOnce(t, a, chooseBackup(t, a, "1", "2"))
		checkBackupNow(t, a, first.ID, "verified")
		time.Sleep(time.Second)
		second := submitDemo(t, a, secondKey, false)
		jobNow(t, a, second.ID, "completed")
		display := currentMessages(t, a)
		if len(display.Todos) != 0 || len(display.Updates) != 3 ||
			display.Updates[0].ID != second.ID || display.Updates[1].ID != first.ID ||
			display.Updates[1].Event != "verified" || display.Updates[2].ID != j.ID {
			t.Fatal("两类结果未按原记录时间倒序，或已校验备份误列为待办")
		}
		revoke := RevokeCommand{Decision: decide(t, a, "3"), Grant: panelForTest(t, a).Vault.Grant}
		if _, err := a.Revoke(t.Context(), revoke); err != nil {
			t.Fatal(err)
		}
		if !errors.Is(a.ConfirmDelivery(t.Context(), display), ErrDenied) {
			t.Fatal("撤销读权后仍将旧备份清单交付页面")
		}
		// 汇总后、移交前后台发现备份区异常。旧视图不能继续充当可信清单。
		display = currentMessages(t, a)
		panel := panelForTest(t, a)
		a.holdBackups()
		for _, old := range []any{display, panel} {
			if !errors.Is(a.ConfirmDelivery(t.Context(), old), ErrStorage) {
				t.Error("备份入口停用后仍交付旧视图")
			}
		}
		fresh := currentMessages(t, a)
		if !fresh.BackupsUnavailable || fresh.JobsUnavailable || len(fresh.Updates) != 2 ||
			fresh.Updates[0].ID != second.ID || fresh.Updates[1].ID != j.ID {
			t.Fatal("重查未单独撤下不可用的备份")
		}
	})
}

func TestMessagesReportIsolatedAndUnavailableSources(t *testing.T) {
	data := t.TempDir()
	a := openApp(t, data)
	defer closeApp(t, a)
	defer a.Stop()
	dir := filepath.Join(data, "private", "tasks")
	if err := os.WriteFile(dir, []byte("阻止枚举"), 0600); err != nil {
		t.Fatal(err)
	}
	if m := currentMessages(t, a); !m.JobsUnavailable || m.BackupsUnavailable || len(m.Todos) != 0 {
		t.Fatal("一方清单不可用影响了另一方")
	}
	if err := os.Rename(dir, filepath.Join(data, "占位")); err != nil {
		t.Fatal(err)
	}
	for area, id := range map[string]string{"tasks": "J" + strings.Repeat("a", 64), "backups": "B" + strings.Repeat("a", 64)} {
		if err := os.MkdirAll(filepath.Join(data, "private", area, id), 0700); err != nil {
			t.Fatal(err)
		}
	}
	m := currentMessages(t, a)
	if m.IsolatedJobs != 1 || m.IsolatedBackups != 1 || len(m.Todos) != 0 || len(m.Updates) != 0 {
		t.Fatal("未按来源区分隔离数量，或给出了未经核实的入口")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.Messages(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("请求中断仍交付消息")
	}
	a.Stop()
	if !errors.Is(a.ConfirmDelivery(t.Context(), m), ErrStopped) {
		t.Fatal("停服后仍交付消息")
	}
}
