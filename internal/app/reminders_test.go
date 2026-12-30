package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestRemindersDoNotEnterManualBackup(t *testing.T) {
	target := t.TempDir()
	a := openBackupApp(t, t.TempDir(), t.TempDir(), target)
	defer closeApp(t, a)
	defer a.Stop()
	c := chooseBackup(t, a, "1", "2")
	j := backupOnce(t, a, c)
	if _, err := a.SetReminders(t.Context(), ReminderCommand{RequestKey: demoKey, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := a.runBackup(t.Context()); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(target, "ZhinianBackups", j.ID+".zip"))
	if err != nil {
		t.Fatal("调整偏好不应打断已签收的备份", err)
	}
	for name, v := range readBackupPackage(t, body) {
		if strings.Contains(name, "settings") || strings.Contains(name, "reminders") || bytes.Contains(v, []byte(demoKey)) {
			t.Fatal("手动备份带入了独立的提醒设置或命令键")
		}
	}
}

// 第一次查询不建立配置。开关随数据目录走，不带到另一份工作台，不生成许可或任务。
func TestRemindersLocalOnlyAndPersistent(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data := t.TempDir()
	other := t.TempDir()
	ctx := t.Context()
	enable := ReminderCommand{RequestKey: demoKey, ExpectedRevision: 0, Enabled: true}
	disable := ReminderCommand{RequestKey: secondKey, ExpectedRevision: 1, Enabled: false}
	for i, dir := range []string{data, other, data, data} {
		func() {
			a := openApp(t, dir)
			defer closeApp(t, a)
			defer a.Stop()
			expected := ReminderSettings{}
			switch i {
			case 2:
				expected = ReminderSettings{Revision: 1, Enabled: true}
			case 3:
				expected = ReminderSettings{Revision: 2, Enabled: false}
			}
			before, err := a.Permissions()
			if err != nil {
				t.Fatal(err)
			}
			if got, err := a.Reminders(ctx); err != nil || got != expected {
				t.Fatal("读取或重启后开关不符", got, err)
			}
			if expected.Revision == 0 {
				if _, err := os.Stat(filepath.Join(dir, "private", "settings")); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("空实例只读查询生成了设置")
				}
			}
			if i == 0 || i == 2 {
				cmd := enable
				if i == 2 {
					cmd = disable
				}
				for range 2 {
					got, err := a.SetReminders(ctx, cmd)
					if err != nil || got.Enabled != cmd.Enabled || got.Revision != expected.Revision+1 {
						t.Fatal("写入或原决定重交产生了错误状态", got, err)
					}
				}
			}
			after, err := a.Permissions()
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("提醒偏好改变了授权")
			}
			if m := currentMessages(t, a); len(m.Todos) != 0 || len(m.Updates) != 0 {
				t.Fatal("提醒开关产生了消息")
			}
		}()
	}
}

func TestRemindersRejectStaleOrIncomplete(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	ctx := t.Context()
	c := ReminderCommand{RequestKey: demoKey, Enabled: true}
	if _, err := a.SetReminders(ctx, ReminderCommand{Enabled: true}); !errors.Is(err, ErrInvalid) {
		t.Fatal("接受空键", err)
	}
	expired, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := a.SetReminders(expired, c); !errors.Is(err, context.Canceled) {
		t.Fatal("写入已过期命令", err)
	}
	if _, err := a.Reminders(expired); !errors.Is(err, context.Canceled) {
		t.Fatal("交付已过期查询", err)
	}
	first, err := a.SetReminders(ctx, c)
	if err != nil || first.Revision != 1 {
		t.Fatal(err)
	}
	for _, stale := range []ReminderCommand{
		{RequestKey: secondKey, Enabled: false},
		{RequestKey: demoKey, Enabled: false},
		{RequestKey: demoKey, ExpectedRevision: 1, Enabled: false},
		{RequestKey: secondKey, ExpectedRevision: 1, Enabled: true},
		{RequestKey: secondKey, ExpectedRevision: 2, Enabled: false},
	} {
		if _, err := a.SetReminders(ctx, stale); !errors.Is(err, ErrConflict) {
			t.Fatal("接受了旧修订、换参或重复状态", err)
		}
	}
	if current, err := a.Reminders(ctx); err != nil || current != first {
		t.Fatal("拒绝后原偏好已变")
	}
	off := ReminderCommand{RequestKey: secondKey, ExpectedRevision: 1, Enabled: false}
	if _, err := a.SetReminders(ctx, off); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetReminders(ctx, c); !errors.Is(err, ErrConflict) {
		t.Fatal("旧页面重新开启提醒", err)
	}
	a.Stop()
	if _, err := a.SetReminders(ctx, off); !errors.Is(err, ErrStopped) {
		t.Fatal("停服后仍能提交偏好")
	}
	if _, err := a.Reminders(ctx); !errors.Is(err, ErrStopped) {
		t.Fatal("停服后仍交付偏好")
	}
}

func TestRemindersConcurrentPages(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	result := make(chan error, 2)
	var wg sync.WaitGroup
	for _, key := range []string{demoKey, secondKey} {
		wg.Go(func() {
			_, err := a.SetReminders(t.Context(), ReminderCommand{RequestKey: key, Enabled: true})
			result <- err
		})
	}
	wg.Wait()
	first, second := <-result, <-result
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, ErrConflict) {
		t.Fatal("并发修改没有恰好一次生效", first, second)
	}
	if v, err := a.Reminders(t.Context()); err != nil || v.Revision != 1 || !v.Enabled {
		t.Fatal("并发后偏好不一致")
	}
}

func TestRemindersKeepDamagedOrNewerSetting(t *testing.T) {
	const key = `"requestKey":"` + demoKey + `"`
	for _, body := range []string{
		`{"schema":2,` + key + `,"enabled":true}`,
		`{"schema":1,` + key + `}`,
		`{"schema":1,` + key + `,"enabled":null}`,
		`{"schema":1,"enabled":true}`,
		`{"schema":1,` + key + `,"enabled":true,"allow":true}`,
		"damaged",
	} {
		dir := t.TempDir()
		a := openApp(t, dir)
		func() {
			defer closeApp(t, a)
			defer a.Stop()
			if body == "damaged" {
				if err := os.MkdirAll(filepath.Join(dir, "private", "settings", "reminders"), 0700); err != nil {
					t.Fatal(err)
				}
			} else if _, err := a.data.SaveSnapshot("settings", "reminders", 0, []byte(body)); err != nil {
				t.Fatal(err)
			}
			if v, err := a.Reminders(t.Context()); !errors.Is(err, ErrStorage) || v.Enabled {
				t.Fatal("损坏或新版配置被采用", err)
			}
			if _, err := a.SetReminders(t.Context(), ReminderCommand{RequestKey: secondKey, ExpectedRevision: 1, Enabled: false}); !errors.Is(err, ErrStorage) {
				t.Fatal("覆盖不认识的偏好", err)
			}
			if body != "damaged" {
				s, err := a.data.ReadSnapshot("settings", "reminders")
				if err != nil || s.Revision != 1 || strings.TrimSpace(string(s.Body)) != body {
					t.Fatal("原配置被改写")
				}
			}
			if _, err := a.Permissions(); err != nil {
				t.Fatal("偏好损坏阻塞权限查询")
			}
		}()
	}
}

func TestRemindersRejectImpossibleSwitch(t *testing.T) {
	for _, revision := range []uint64{1, 2} {
		func() {
			a := openApp(t, t.TempDir())
			defer closeApp(t, a)
			defer a.Stop()
			if revision == 2 {
				if _, err := a.SetReminders(t.Context(), ReminderCommand{RequestKey: demoKey, Enabled: true}); err != nil {
					t.Fatal(err)
				}
			}
			// 直接保存封装正确的异常值。首代仍关或第二代仍开都不可能由正常切换产生。
			body := []byte(`{"schema":1,"requestKey":"` + secondKey + `","enabled":` + strconv.FormatBool(revision == 2) + `}`)
			if _, err := a.data.SaveSnapshot("settings", "reminders", revision-1, body); err != nil {
				t.Fatal(err)
			}
			if v, err := a.Reminders(t.Context()); !errors.Is(err, ErrStorage) || v.Enabled {
				t.Errorf("采用了没有切换的第 %d 代", revision)
			}
			if _, err := a.SetReminders(t.Context(), ReminderCommand{RequestKey: demoKey, ExpectedRevision: revision, Enabled: revision == 1}); !errors.Is(err, ErrStorage) {
				t.Errorf("覆盖了矛盾的第 %d 代", revision)
			}
			s, err := a.data.ReadSnapshot("settings", "reminders")
			if err != nil || s.Revision != revision || !bytes.Equal(s.Body, body) {
				t.Errorf("改写了矛盾的第 %d 代", revision)
			}
		}()
	}
}
