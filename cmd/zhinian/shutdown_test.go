package main

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/local"
)

type slowWindow struct {
	calls   atomic.Int32
	blocked chan struct{}
	release chan struct{}
}

func (w *slowWindow) Write(b []byte) (int, error) {
	if w.calls.Add(1) == 3 {
		// 启动地址、初始码已输出。暂停第二个启动器请求的新码。
		close(w.blocked)
		<-w.release
	}
	return len(b), nil
}

type watchedListener struct {
	net.Listener
	closed chan struct{}
}

func (l *watchedListener) Close() error {
	err := l.Listener.Close()
	close(l.closed)
	return err
}

func TestStopDuringActivation(t *testing.T) {
	for _, forced := range []bool{false, true} {
		t.Run(map[bool]string{false: "停止监听", true: "连接已被强制关闭"}[forced], func(t *testing.T) {
			root := t.TempDir()
			data, err := local.OpenData(root)
			if err != nil {
				t.Fatal(err)
			}
			l, err := listen()
			if err != nil {
				t.Fatal(err)
			}
			observed := &watchedListener{Listener: l, closed: make(chan struct{})}
			window := &slowWindow{blocked: make(chan struct{}), release: make(chan struct{})}
			unblock := sync.OnceFunc(func() { close(window.release) })
			defer unblock()
			ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
			defer stop()
			var count atomic.Int32
			ready := make(chan struct{})
			show := func(string) error {
				if count.Add(1) == 1 {
					close(ready)
				}
				return nil
			}
			done := make(chan error, 1)
			second := make(chan error, 1)
			grace := 2 * time.Second
			if forced {
				grace = 30 * time.Millisecond
			}
			go func() {
				err := run(ctx, observed, window, data, show, grace, app.New)
				done <- errors.Join(err, data.Close())
			}()
			select {
			case <-ready:
			case err := <-done:
				t.Fatal(err)
			case <-ctx.Done():
				t.Fatal("启动超时")
			}
			go func() { second <- launch(t.Context(), []string{"-data", root}, io.Discard, show) }()
			select {
			case <-window.blocked:
			case <-ctx.Done():
				t.Fatal("未触发新配对码输出")
			}
			stop()
			select {
			case <-observed.closed:
			case <-time.After(3 * time.Second):
				t.Fatal("未停接请求")
			}
			if forced {
				// 等客户端实际观察到断连，确保确实进入超时强关分支。
				if err := <-second; err == nil {
					t.Fatal("连接关闭仍成功唤醒")
				}
				select {
				case <-done:
					t.Fatal("回调未结束就交还数据根")
				case <-time.After(30 * time.Millisecond):
				}
				if d, err := local.OpenData(root); !errors.Is(err, local.ErrInUse) {
					if err == nil {
						_ = d.Close()
					}
					t.Error("仍有活动请求时已放锁")
				}
			}
			unblock()
			if !forced && <-second == nil {
				t.Error("已经停服仍回复成功")
			}
			select {
			case err := <-done:
				if forced && !errors.Is(err, context.DeadlineExceeded) || !forced && err != nil {
					t.Fatal("异常停服结果", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("未等请求退出")
			}
			if count.Load() != 1 {
				t.Fatal("停止监听后又打开网页")
			}
		})
	}
}
