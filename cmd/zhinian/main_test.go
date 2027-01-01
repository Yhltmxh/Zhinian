package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/local"
)

// 目录锁、实例和管道的关闭失败都必须使启动器测试失败。
func checkClose(t *testing.T, c io.Closer) {
	t.Helper()
	if err := c.Close(); err != nil {
		t.Error("未能释放测试资源", err)
	}
}

func TestLoopbackEmbeddedAndShutdown(t *testing.T) {
	l, err := listen()
	if err != nil {
		t.Fatal(err)
	}
	addr, port, err := net.SplitHostPort(l.Addr().String())
	if err != nil || addr != "127.0.0.1" || port == "" || port == "0" {
		t.Fatal("应绑定 IPv4 回环动态端口")
	}
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	done := make(chan error, 1)
	data, err := local.OpenData(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, data)
	go func() { done <- run(ctx, l, io.Discard, data, nil, time.Second, app.New) }()
	client := http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 2 * time.Second}
	defer client.CloseIdleConnections()
	for path, want := range map[string]string{"/": "知年", "/app.css": "body", "/app.js": "知年"} {
		res, err := client.Get("http://" + l.Addr().String() + path)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(res.Body)
		if closeErr := res.Body.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil || res.StatusCode != 200 || !strings.Contains(string(data), want) {
			t.Errorf("资源未嵌入 %s", path)
		}
	}
	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("停服未退出")
	}
}

func TestSecondLaunch(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		firstManual, secondManual bool
		opens                     int32
	}{
		{"均允许", false, false, 2},
		{"原进程手动", true, false, 0},
		{"后启动手动", false, true, 1},
		{"均手动", true, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) { checkLaunches(t, tc.firstManual, tc.secondManual, tc.opens) })
	}
}

func checkLaunches(t *testing.T, firstManual, secondManual bool, want int32, targets ...string) {
	t.Helper()
	dir := t.TempDir()
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	r, w := io.Pipe()
	defer checkClose(t, r)
	var opened atomic.Int32
	ready := make(chan struct{})
	browse := func(host string) error {
		if !strings.HasPrefix(host, "127.0.0.1:") {
			return os.ErrInvalid
		}
		if opened.Add(1) == 1 {
			close(ready)
		}
		return nil
	}
	args := append([]string{"-data", dir}, targets...)
	firstArgs := args
	if firstManual {
		firstArgs = append(firstArgs, "-no-browser")
	}
	if secondManual {
		args = append(args, "-no-browser")
	}
	done := make(chan error, 1)
	go func() { err := launch(ctx, firstArgs, w, browse); _ = w.Close(); done <- err }()
	lines := bufio.NewScanner(r)
	if !lines.Scan() || !strings.HasPrefix(lines.Text(), "知年 http://127.0.0.1:") {
		t.Fatal("未显示本机地址")
	}
	if !lines.Scan() || !strings.HasPrefix(lines.Text(), "配对码 ") {
		t.Fatal("未在原实例配对")
	}
	first := lines.Text()
	// 启用自动打开时，等待首次回调。手动模式以已读到运行窗口的两行输出为准。
	if !firstManual {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal("未打开页面")
		}
	}
	var output bytes.Buffer
	second := make(chan error, 1)
	go func() {
		second <- launch(ctx, args, &output, func(string) error {
			t.Error("第二个进程不应自行打开浏览器")
			return os.ErrInvalid
		})
	}()
	if !lines.Scan() || !strings.HasPrefix(lines.Text(), "配对码 ") || lines.Text() == first {
		t.Fatal("未重新唤醒原窗口")
	}
	select {
	case err := <-second:
		if err != nil || opened.Load() != want || strings.Contains(output.String(), "配对码") ||
			strings.Contains(output.String(), strings.TrimPrefix(first, "配对码 ")) ||
			strings.Contains(output.String(), strings.TrimPrefix(lines.Text(), "配对码 ")) || !strings.Contains(output.String(), "原窗口") {
			t.Fatalf("握手或打开次数不符，期望 %d 实得 %d，错误 %v", want, opened.Load(), err)
		}
	case <-ctx.Done():
		t.Fatal("第二个进程没有退出")
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal("原实例退出失败", err)
	}
	data, err := local.OpenData(dir)
	if err != nil {
		t.Fatal("退出后未释放目录", err)
	}
	if err := data.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestNoLaunchOnFalseAcknowledgement(t *testing.T) {
	var calls atomic.Int32
	spoof := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/api/activate" || r.Header.Get("X-Zhinian-Activation") == "" || r.URL.RawQuery != "" {
			t.Error("请求未使用专用凭据头")
		}
		if calls.Load() == 1 {
			http.Redirect(w, r, "/redirected", http.StatusTemporaryRedirect)
			return
		}
		// 回显请求即使返回 200，也不能证明这是原来的进程。
		w.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(w, `{"receipt":"`+r.Header.Get("X-Zhinian-Activation")+`"}`); err != nil {
			t.Error("无法发送模拟回执")
		}
	}))
	defer spoof.Close()
	dir := t.TempDir()
	data, err := local.OpenData(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, data)
	i, err := data.Announce(strings.TrimPrefix(spoof.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, i)
	var output bytes.Buffer
	for attempt := int32(1); attempt <= 2; attempt++ {
		err = launch(t.Context(), []string{"-data", dir}, &output, func(string) error { t.Fatal("错误回执不得打开网页"); return nil })
		if err == nil || calls.Load() != attempt || output.Len() != 0 {
			t.Fatal("重定向或伪造回执被接受")
		}
	}
}

func TestLaunchInput(t *testing.T) {
	for _, args := range [][]string{{"-data", ""}, {"-data", "../private"}, {"-bad-option"}, {"unexpected"}} {
		var output bytes.Buffer
		ctx, stop := context.WithCancel(t.Context())
		stop()
		if err := launch(ctx, args, &output, nil); err == nil || output.Len() != 0 {
			t.Fatal("不安全的启动参数被接受")
		}
	}
}
