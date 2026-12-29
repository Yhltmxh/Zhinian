// 命令 zhinian 在本机启动知年工作台，控制台负责显示临时配对码。
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/httpui"
)

func listen() (net.Listener, error) { return net.Listen("tcp4", "127.0.0.1:0") }

// 给 HTTP 库一个固定的诊断出口，原始请求和 panic 详情不得进日志。
type diagnostic struct{}

// Write 只报告有请求失败，避免库默认日志复述请求内容或路径。
func (diagnostic) Write(p []byte) (int, error) {
	if _, err := fmt.Fprintln(os.Stderr, "本机请求处理失败，请重新查看任务状态。"); err != nil {
		return 0, err
	}
	return len(p), nil
}

// run 接管监听器，启动窗口用于交互，不向诊断流写入配对信息。
func run(ctx context.Context, l net.Listener, out io.Writer) error {
	host := l.Addr().String()
	ui := httpui.New(host, func(code string) error {
		_, err := fmt.Fprintln(out, "配对码", code)
		return err
	})
	server := http.Server{
		Handler: ui, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10,
		ErrorLog: log.New(diagnostic{}, "", 0),
	}
	if _, err := fmt.Fprintf(out, "知年 http://%s/\n", host); err != nil {
		return errors.Join(err, l.Close())
	}
	if err := ui.PairingCode(); err != nil {
		return errors.Join(err, l.Close())
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(l) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	// 先停接请求再等处理返回。超时强制关闭连接，仍须收回 Serve 的退出结果。
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := server.Shutdown(shutdown)
	if err != nil {
		err = errors.Join(err, server.Close())
	}
	if serveErr := <-done; !errors.Is(serveErr, http.ErrServerClosed) {
		err = errors.Join(err, serveErr)
	}
	return err
}

func start() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	l, err := listen()
	if err != nil {
		return err
	}
	return run(ctx, l, os.Stdout)
}

func main() {
	if err := start(); err != nil {
		fmt.Fprintln(os.Stderr, "知年未能正常启停，请检查本机回环网络和窗口状态。")
		os.Exit(1)
	}
}
