package app

import (
	"errors"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"
)

func TestWriteFailureHidesPath(t *testing.T) {
	dir := t.TempDir()
	a := openApp(t, dir)
	defer closeApp(t, a)
	// 限制仅作用于本测试进程。用真实文件写失败保证能发现底层 PathError 透传。
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Fatal(err)
	}
	bound := old
	bound.Cur = 512
	signal.Ignore(syscall.SIGXFSZ)
	defer signal.Reset(syscall.SIGXFSZ)
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &bound); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
			t.Error(err)
		}
	}()
	j, err := a.Submit(t.Context(), DemoCommand{RequestKey: demoKey})
	if !errors.Is(err, ErrStorage) || j.ID != "" {
		t.Fatal("文件短写后错误签收")
	}
	var pathErr *os.PathError
	if errors.As(err, &pathErr) || strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), ".writing-") {
		t.Fatal("签收错误包含路径")
	}
	list, err := a.Jobs()
	if err != nil || len(list.Jobs) != 0 || list.Isolated != 0 {
		t.Fatal("写入失败后遗留任务")
	}
}
