package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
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
	defer checkClose(t, data)
	l, err := listen()
	if err != nil {
		t.Fatal(err)
	}
	origin := "http://" + l.Addr().String()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	var out bytes.Buffer
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, l, &out, data, func(string) error { close(ready); return nil }, time.Second, app.New)
	}()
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

// 已签收任务的共享目录无法列出时，进程必须停服并把错误交回启动器。
// 若只让循环静默退出，新页面仍会以为后台能处理接单。
func TestWorkerFailureStopsServing(t *testing.T) {
	dir := t.TempDir()
	d, err := local.OpenData(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, d)
	if err := os.WriteFile(filepath.Join(dir, "private", "tasks"), []byte("阻塞任务目录"), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := listen()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	if err := run(ctx, l, io.Discard, d, nil, time.Second, app.New); !errors.Is(err, app.ErrStorage) || ctx.Err() != nil {
		t.Fatal("未随后台存储故障停止", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "private", "run", "contact.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("停服后仍有可唤醒凭据")
	}
}
