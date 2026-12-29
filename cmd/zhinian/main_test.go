package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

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
	go func() { done <- run(ctx, l, io.Discard) }()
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
