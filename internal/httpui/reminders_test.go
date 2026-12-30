package httpui

import (
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

func TestReminderSettingsRequireExplicitSwitch(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	const api = "settings/reminders"
	const empty = `{"enabled":false,"revision":0}`
	archiveAPI(t, s, "", api, nil, 401, nil)
	key := strings.Repeat("e", 32)
	data := map[string]any{"requestKey": key, "expectedRevision": 0, "enabled": true}
	archiveAPI(t, s, "", api, data, 401, nil)
	for _, field := range []string{"requestKey", "expectedRevision", "enabled"} {
		value := data[field]
		delete(data, field)
		archiveAPI(t, s, token, api, data, 400, nil)
		data[field] = nil
		archiveAPI(t, s, token, api, data, 400, nil)
		data[field] = value
	}
	for _, bad := range []string{
		`{"requestKey":"` + key + `","expectedRevision":0,"enabled":true,"enabled":false}`,
		`{"requestKey":"` + key + `","expectedRevision":0,"enabled":"true"}`,
		`{"requestKey":"` + key + `","expectedRevision":0,"enabled":true,"grant":"private"}`,
	} {
		if got := serve(s, request("POST", "/api/"+api, bad, token)); got.Code != 400 || strings.Contains(got.Body.String(), "private") {
			t.Fatal("接受模糊的设置或回显原始请求")
		}
	}
	if b := archiveAPI(t, s, token, api, nil, 200, nil); b != empty {
		t.Fatal("初始状态不符")
	}
	for range 2 {
		if b := archiveAPI(t, s, token, api, data, 200, nil); b != `{"enabled":true,"revision":1}` {
			t.Fatal("返回了命令键或开关修订不符")
		}
	}
	data["requestKey"] = strings.Repeat("a", 32)
	data["enabled"] = false
	archiveAPI(t, s, token, api, data, 409, nil)
	data["expectedRevision"] = 1
	archiveAPI(t, s, token, api, data, 200, nil)
	var v app.ReminderSettings
	archiveAPI(t, s, token, api, nil, 200, &v)
	if v.Enabled || v.Revision != 2 {
		t.Fatal("无法明确关闭工作台提醒")
	}
}

func TestReminderSettingsRecheckSession(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	const api = "settings/reminders"
	expire := func(after int) {
		s.now = func() time.Time {
			after--
			if after < 0 {
				return time.Now().Add(time.Hour)
			}
			return time.Now()
		}
	}
	expire(1)
	archiveAPI(t, s, token, api, nil, 401, nil)
	expire(2)
	cmd := app.ReminderCommand{RequestKey: strings.Repeat("e", 32), Enabled: true}
	archiveAPI(t, s, token, api, cmd, 401, nil)
	s.now = time.Now
	var v app.ReminderSettings
	archiveAPI(t, s, token, api, nil, 200, &v)
	if v.Enabled || v.Revision != 0 {
		t.Fatal("会话过期后仍写了设置")
	}
	// 命令落盘后会话才到期。不得交付原结果，重查仍能找回该次设置。
	expire(3)
	archiveAPI(t, s, token, api, cmd, 401, nil)
	s.now = time.Now
	archiveAPI(t, s, token, api, nil, 200, &v)
	if !v.Enabled || v.Revision != 1 {
		t.Fatal("未能查回已保存的开关")
	}
}
