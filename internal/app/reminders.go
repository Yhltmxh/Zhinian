package app

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

// ReminderSettings 是本机数据目录的工作台显示偏好，不授予通知、读取或后台运行权限。
type ReminderSettings struct {
	// Enabled 只控制工作台中的待办计数，关闭后消息仍可查询。
	Enabled bool `json:"enabled"`
	// Revision 来自本条偏好的独立修订。首次设置前为零。
	Revision uint64 `json:"revision"`
}

// ReminderCommand 只设置已经决定的值。禁止用反转命令，以免丢回执后重复切换。
type ReminderCommand struct {
	// RequestKey 每次切换生成新的 32 位小写十六进制键，原请求重交不可改变参数。
	RequestKey string `json:"requestKey"`
	// ExpectedRevision 必须是页面看到的偏好修订，与许可修订无关。
	ExpectedRevision uint64 `json:"expectedRevision"`
	// Enabled 为用户明确选择的开关状态。
	Enabled bool `json:"enabled"`
}

// 回执与偏好同代保存，旧决定受预期修订约束，无需保留完整操作历史。
type reminderRecord struct {
	// Schema 仅接受首版，保留无法解读的原件。
	Schema int `json:"schema"`
	// RequestKey 是最近一次有效切换的决定键，不交付给页面。
	RequestKey string `json:"requestKey"`
	// Enabled 必须明确保存布尔值，不能将缺字段当作关闭。
	Enabled *bool `json:"enabled"`
}

// 修订须能由工作台按原值回传。
const lastReminderRevision = 1<<53 - 1

// 调用方持有应用锁。仅首次读取不存在的记录时返回默认关闭，不创建文件。
func (a *App) readReminders() (ReminderSettings, string, error) {
	s, err := a.data.ReadSnapshot("settings", "reminders")
	if errors.Is(err, os.ErrNotExist) {
		return ReminderSettings{}, "", nil
	}
	var saved reminderRecord
	if err != nil || s.Revision == 0 || s.Revision > lastReminderRevision ||
		json.Unmarshal(s.Body, &saved, json.RejectUnknownMembers(true)) != nil ||
		saved.Schema != 1 || !commandKey.MatchString(saved.RequestKey) || saved.Enabled == nil {
		return ReminderSettings{}, "", ErrStorage
	}
	// 首版从关闭开始，只有改变状态才增加修订。不能接受封装正确但未切换的记录。
	if *saved.Enabled != (s.Revision%2 == 1) {
		return ReminderSettings{}, "", ErrStorage
	}
	return ReminderSettings{Enabled: *saved.Enabled, Revision: s.Revision}, saved.RequestKey, nil
}

// Reminders 只查询显示偏好。读取失败时撤下提醒，权限与消息各自独立查询。
func (a *App) Reminders(ctx context.Context) (ReminderSettings, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return ReminderSettings{}, ErrStopped
	}
	if err := ctx.Err(); err != nil {
		return ReminderSettings{}, err
	}
	v, _, err := a.readReminders()
	if err != nil {
		return ReminderSettings{}, err
	}
	if err := ctx.Err(); err != nil {
		return ReminderSettings{}, err
	}
	return v, nil
}

// SetReminders 只在当前修订上接受一次切换。可按原键原值查回最近一次结果，
// 其他过期决定需先重查。写入报错时不得推断未落盘或自动重放。
func (a *App) SetReminders(ctx context.Context, c ReminderCommand) (ReminderSettings, error) {
	if !commandKey.MatchString(c.RequestKey) || c.ExpectedRevision >= lastReminderRevision {
		return ReminderSettings{}, ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return ReminderSettings{}, ErrStopped
	}
	if err := ctx.Err(); err != nil {
		return ReminderSettings{}, err
	}
	current, key, err := a.readReminders()
	if err != nil {
		return ReminderSettings{}, err
	}
	if err := ctx.Err(); err != nil {
		return ReminderSettings{}, err
	}
	if c.RequestKey == key && current.Revision == c.ExpectedRevision+1 && current.Enabled == c.Enabled {
		return current, nil
	}
	if c.RequestKey == key || current.Revision != c.ExpectedRevision || c.Enabled == current.Enabled {
		return ReminderSettings{}, ErrConflict
	}
	b, err := json.Marshal(reminderRecord{Schema: 1, RequestKey: c.RequestKey, Enabled: &c.Enabled})
	if err != nil {
		return ReminderSettings{}, ErrStorage
	}
	if err := ctx.Err(); err != nil {
		return ReminderSettings{}, err
	}
	written, err := a.data.SaveSnapshot("settings", "reminders", current.Revision, b)
	if errors.Is(err, local.ErrRevision) {
		return ReminderSettings{}, ErrConflict
	}
	if err != nil {
		return ReminderSettings{}, ErrStorage
	}
	return ReminderSettings{Enabled: c.Enabled, Revision: written.Revision}, nil
}
