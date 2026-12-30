package httpui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

const stopPath = "/api/runtime/stop"
const stopBody = `{"confirm":true}`

func TestStopOnlyThisInstance(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	before := accepted(t, serve(s, request("POST", "/api/jobs/demo", submitBody, token)), 202)
	for range 2 {
		w := serve(s, request("POST", stopPath, stopBody, token))
		if w.Code != 202 || w.Body.String() != `{"stopping":true}` {
			t.Fatal("未确认正在停止", w.Code)
		}
	}
	if _, err := s.App.Submit(t.Context(), app.DemoCommand{RequestKey: "35be966de7bf4eee8cb91bb1731f1234"}); !errors.Is(err, app.ErrStopped) {
		t.Fatal("已收停服命令仍然接单")
	}
	if got, err := s.App.GetJob(before.ID); err != nil || got.State != before.State || got.Revision != before.Revision {
		t.Fatal("停服改变了已签收任务")
	}
	// 即使重用相同的回环端口，旧页面也不能让另一个实例退出。
	other, fresh := taskServer(t, t.TempDir())
	if w := serve(other, request("POST", stopPath, stopBody, token)); w.Code != 401 {
		t.Fatal("另一实例接受了旧会话")
	}
	accepted(t, serve(other, request("POST", "/api/jobs/demo", submitBody, fresh)), 202)
}

func TestStopRequiresExplicitDecision(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	for _, body := range []string{"", "{}", "null", `{"confirm":null}`, `{"confirm":false}`, `{"confirm":"true"}`, `{"confirm":true,"confirm":true}`, `{"confirm":true,"pid":1}`, `{"confirm":true}{}`} {
		if w := serve(s, request("POST", stopPath, body, token)); w.Code != 400 {
			t.Errorf("缺少明确决定或附加参数未拒绝，响应 %d", w.Code)
		}
	}
	if w := serve(s, request("GET", stopPath, "", token)); w.Code != 404 {
		t.Fatal("停服入口允许只读请求")
	}
	if w := serve(s, request("POST", stopPath, stopBody, "")); w.Code != 401 {
		t.Fatal("未配对也能停服")
	}
	r := request("POST", stopPath, stopBody, token)
	r.Header.Set("Origin", "http://127.0.0.1:53108")
	if w := serve(s, r); w.Code != 403 {
		t.Fatal("未拒绝异源")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if w := serve(s, request("POST", stopPath, stopBody, token).WithContext(ctx)); w.Code < 400 {
		t.Fatal("请求已中断仍然接受停服")
	}
	accepted(t, serve(s, request("POST", "/api/jobs/demo", submitBody, token)), 202)
	s.App = nil
	if w := serve(s, request("POST", stopPath, stopBody, token)); w.Code != 503 {
		t.Fatal("没有实例却接受停服")
	}
}

func TestStopRechecksSession(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	r := request("POST", stopPath, stopBody, token)
	r.Body = delayedBody{strings.NewReader(stopBody), func() {
		s.now = func() time.Time { return time.Now().Add(time.Hour) }
	}}
	if w := serve(s, r); w.Code != 401 {
		t.Fatal("读取命令时配对过期仍然停服")
	}
	s.now = time.Now
	accepted(t, serve(s, request("POST", "/api/jobs/demo", submitBody, token)), 202)
}
