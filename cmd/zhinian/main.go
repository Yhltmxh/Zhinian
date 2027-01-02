// 命令 zhinian 默认启动本机工作台，另可显式选择独立的开发试调目录。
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
	"sync"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/httpui"
	"github.com/Yhltmxh/Zhinian/internal/local"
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
func run(ctx context.Context, l net.Listener, out io.Writer, data *local.Data, browse func(string) error, grace time.Duration, newCore func(*local.Data) *app.App) (result error) {
	host := l.Addr().String()
	instance, err := data.Announce(host)
	if err != nil {
		return errors.Join(err, l.Close())
	}
	defer func() { result = errors.Join(result, instance.Close()) }()
	ctx, cancelRequests := context.WithCancel(ctx)
	var admission sync.Mutex
	var active sync.WaitGroup
	// 关掉连接只中断网络 I/O。已进入的显示回调和文件提交仍可能运行。
	// 先在同一把锁内停止登记，再等待全部处理返回，最后才清理联络信息和释放目录。
	defer func() {
		admission.Lock()
		cancelRequests()
		admission.Unlock()
		active.Wait()
	}()
	ui := httpui.New(host, func(code string) error {
		_, err := fmt.Fprintln(out, "配对码", code)
		return err
	})
	open := func() {
		if ctx.Err() == nil && browse != nil && browse(host) != nil {
			// 默认浏览器不可用时仍能复制启动窗口的地址，后台不因此退出。
			fmt.Fprintln(os.Stderr, "未能打开默认浏览器，请复制上方本机地址。")
		}
	}
	ui.Activate = func(proof string) (string, error) {
		receipt, manual, err := instance.Accept(proof)
		if err != nil {
			return "", err
		}
		if err := ui.PairingCode(); err != nil {
			return "", err
		}
		if !manual {
			open()
		}
		// 显示或打开浏览器可能耗时，停服后不能再确认唤醒成功。
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return receipt, nil
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		admission.Lock()
		if ctx.Err() != nil {
			admission.Unlock()
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		active.Add(1)
		admission.Unlock()
		defer active.Done()
		ui.ServeHTTP(w, r)
	})
	server := http.Server{
		Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10,
		ErrorLog: log.New(diagnostic{}, "", 0),
	}
	if _, err := fmt.Fprintf(out, "知年 http://%s/\n", host); err != nil {
		return errors.Join(err, l.Close())
	}
	if err := ui.PairingCode(); err != nil {
		return errors.Join(err, l.Close())
	}
	// 后台属于进程。先装配唯一入口，交给 HTTP 前确保没有未受管理的执行循环。
	core := newCore(data)
	ui.App = core
	workerDone := make(chan error, 1)
	go func() {
		workerErr := core.Run(ctx)
		// 进度无法持久保存时停止服务，不能继续接收无法处理的新任务。
		cancelRequests()
		workerDone <- workerErr
	}()
	defer func() {
		core.Stop()
		err := <-workerDone
		// 极早停服时 Stop 可能先于 Run 获得入口锁。
		if !errors.Is(err, app.ErrStopped) {
			result = errors.Join(result, err)
		}
	}()
	done := make(chan error, 1)
	go func() { done <- server.Serve(l) }()
	open()
	select {
	case err := <-done:
		cancelRequests()
		return errors.Join(err, server.Close())
	case <-ctx.Done():
	}
	core.Stop()
	// 先停接请求再等处理返回。超时强制关闭连接，仍须收回 Serve 的退出结果。
	shutdown, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	err = server.Shutdown(shutdown)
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
	return launch(ctx, os.Args[1:], os.Stdout, local.OpenBrowser)
}

func main() {
	if err := start(); err != nil {
		if len(os.Args) > 1 && os.Args[1] == "-api-test" {
			fmt.Fprintln(os.Stderr, "API 测试未通过。请在 Windows 用 -api-test setup 核对设置与原任务，退出测试工作台后再用 -api-test check 检查。结果不明时勿重发。")
		} else if errors.Is(err, local.ErrLibrary) {
			fmt.Fprintln(os.Stderr, local.LibraryFailure(err))
		} else {
			fmt.Fprintln(os.Stderr, "知年未能正常启停，请检查原窗口、数据目录权限、本机回环网络和启动参数。")
		}
		os.Exit(1)
	}
}
