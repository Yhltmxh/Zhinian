package app

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"testing"
)

func TestWriteFailureHidesPath(t *testing.T) {
	dir := os.Getenv("ZHINIAN_TEST_SHORT_WRITE")
	if dir == "" {
		// 文件上限也会限制 go test 自身的缓存日志。只在不持有父进程日志的子进程注入。
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestWriteFailureHidesPath$", "-test.v")
		cmd.Env = []string{"ZHINIAN_TEST_SHORT_WRITE=" + t.TempDir()}
		output, err := cmd.CombinedOutput()
		if err != nil || !bytes.Contains(output, []byte("--- PASS: TestWriteFailureHidesPath ")) {
			t.Fatal("独立进程未证实短写拒绝及诊断隔离", err)
		}
		return
	}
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
