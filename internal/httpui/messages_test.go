package httpui

import (
	"encoding/json/v2"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

func TestMessagesRequireCurrentSession(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	archiveAPI(t, s, "", "messages", nil, 401, nil)
	archiveAPI(t, s, token, "messages", struct{}{}, 404, nil)
	if w := serve(s, request("GET", "/api/messages?task=1", "", token)); w.Code != 403 {
		t.Fatal("允许任意指定记录")
	}
	// 第一次会话检查通过，汇总完成时失效，整份响应都必须丢弃。
	calls := 0
	s.now = func() time.Time {
		calls++
		if calls > 1 {
			return time.Now().Add(time.Hour)
		}
		return time.Now()
	}
	if result := archiveAPI(t, s, token, "messages", nil, 401, nil); result != `{"error":"session_expired"}` {
		t.Fatal("会话失效后仍交付消息")
	}
}

func TestMessagesOnlyReferenceOriginalRecords(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	const empty = `{"todos":[],"updates":[],"isolatedJobs":0,"isolatedBackups":0,"jobsUnavailable":false,"backupsUnavailable":false}`
	if value := archiveAPI(t, s, token, "messages", nil, 200, nil); value != empty {
		t.Fatal("空实例的待办和普通消息不为空")
	}
	j := accepted(t, serve(s, request("POST", "/api/jobs/demo", submitBody, token)), 202)
	if value := archiveAPI(t, s, token, "messages", nil, 200, nil); value != empty {
		t.Fatal("尚未开始的试跑产生了消息")
	}
	c := app.CancelCommand{ExpectedRevision: j.Revision, All: true, RequestKey: strings.Repeat("a", 32)}
	stopped, err := s.App.Cancel(t.Context(), j.ID, c)
	if err != nil {
		t.Fatal("停止合成任务失败")
	}
	var page struct {
		Updates []map[string]string `json:"updates"`
	}
	result := archiveAPI(t, s, token, "messages", nil, 200, &page)
	if len(page.Updates) != 1 || len(page.Updates[0]) != 4 || page.Updates[0]["id"] != j.ID ||
		page.Updates[0]["kind"] != "demo" || page.Updates[0]["event"] != "cancelled" || page.Updates[0]["updated"] == "" {
		t.Fatal("消息应只返回任务引用、种类、结果和更新时间")
	}
	if again := archiveAPI(t, s, token, "messages", nil, 200, nil); result != again {
		t.Fatal("刷新重复产生了消息")
	}
	if after, err := s.App.GetJob(j.ID); err != nil || after.Revision != stopped.Revision || after.State != stopped.State {
		t.Fatal("查看消息改变了原任务")
	}
	var fields map[string]any
	if json.Unmarshal([]byte(result), &fields) != nil || len(fields) != 6 {
		t.Fatal("消息返回了额外的内部字段")
	}
}
