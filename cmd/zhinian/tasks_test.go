package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/local"
)

// 先由非页面入口签收，在本机真实监听端口用新页面会话取回同一 ID。不以页面轮询驱动任务。
func TestRestartAndPairToExistingTask(t *testing.T) {
	dir := t.TempDir()
	data, err := local.OpenData(dir)
	if err != nil {
		t.Fatal(err)
	}
	j, err := app.New(data).Submit(t.Context(), app.DemoCommand{RequestKey: "1132a9f257df47729568bbc6f5f50f24"})
	if closeErr := data.Close(); err != nil || closeErr != nil {
		t.Fatal("预先签收失败", err, closeErr)
	}
	data, err = local.OpenData(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	l, err := listen()
	if err != nil {
		t.Fatal(err)
	}
	origin := "http://" + l.Addr().String()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	var out bytes.Buffer
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- run(ctx, l, &out, data, func(string) error { close(ready); return nil }, time.Second) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error("停服失败", err)
		}
	}()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal("后台启动超时")
	}
	fields := strings.Fields(out.String())
	if len(fields) != 4 {
		t.Fatal("未显示配对信息")
	}
	client := http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 2 * time.Second}
	defer client.CloseIdleConnections()
	call := func(method, path, body, token string, dst any) {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, method, origin+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("X-Zhinian-Request", "1")
		if token != "" {
			r.Header.Set("X-Zhinian-Session", token)
		}
		if method == "POST" {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Origin", origin)
		}
		res, err := client.Do(r)
		if err != nil {
			t.Fatal("回环请求失败")
		}
		b, err := io.ReadAll(res.Body)
		if closeErr := res.Body.Close(); err != nil || closeErr != nil || res.StatusCode != 200 || json.Unmarshal(b, dst) != nil {
			t.Fatal("未能配对或查询任务", res.StatusCode)
		}
	}
	var session struct {
		Token string `json:"token"`
	}
	call("POST", "/api/pair", `{"code":"`+fields[3]+`"}`, "", &session)
	if session.Token == "" {
		t.Fatal("未签发令牌")
	}
	for {
		var got app.Job
		call("GET", "/api/jobs/"+j.ID, "", session.Token, &got)
		if got.ID != j.ID {
			t.Fatal("任务身份不符")
		}
		if got.State == "completed" {
			if got.Revision != 5 || len(got.Items) != 3 || got.Items[0].Outcome != "done" || got.Items[1].Outcome != "reused" || got.Items[2].Outcome != "failed" {
				t.Fatal("预检完成状态不符")
			}
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("未完成任务")
		case <-time.After(20 * time.Millisecond):
		}
	}
}
