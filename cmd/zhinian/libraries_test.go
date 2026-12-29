package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

func TestLaunchWithLibraries(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data, vault, sources := t.TempDir(), t.TempDir(), t.TempDir()
	other, err := local.OpenData(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, other)
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	var output bytes.Buffer
	called := false
	err = launch(ctx, []string{"-data", data, "-vault", vault, "-sources", sources}, &output, func(string) error {
		called = true
		defer stop()
		if _, err := other.OpenVault(vault); !errors.Is(err, local.ErrInUse) {
			t.Error("工作台未占有主库", err)
		}
		if _, err := other.OpenSources(sources, false); !errors.Is(err, local.ErrInUse) {
			t.Error("工作台未占有资料库", err)
		}
		return nil
	})
	if err != nil || !called || bytes.Contains(output.Bytes(), []byte(vault)) || bytes.Contains(output.Bytes(), []byte(sources)) {
		t.Fatal("指定双库时未安全启动", err)
	}
	if _, err := other.OpenVault(vault); err != nil {
		t.Fatal("退出后没有释放主库", err)
	}
	if _, err := other.OpenSources(sources, false); err != nil {
		t.Fatal("退出后没有释放资料库", err)
	}
}

func TestInvalidLibrariesBeforeLaunch(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	vault := filepath.Join(dir, "notes")
	if err := os.Mkdir(vault, 0700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"-data", filepath.Join(vault, "new", "data"), "-vault", vault},
		{"-data", vault, "-sources", vault},
		{"-data", t.TempDir(), "-sources", dir, "-vault", vault},
		{"-data", t.TempDir(), "-vault", filepath.Join(dir, "missing")},
		{"-data", t.TempDir(), "-vault="},
		{"-data", t.TempDir(), "-sources="},
	} {
		var output bytes.Buffer
		ctx, stop := context.WithCancel(t.Context())
		stop()
		if err := launch(ctx, args, &output, nil); err == nil || output.Len() != 0 {
			t.Fatal("冲突目录仍启动工作台")
		}
		if files, err := os.ReadDir(vault); err != nil || len(files) != 0 {
			t.Fatal("拒绝前把运行文件放进了主库")
		}
	}
}

func TestNoActivationOfLibrary(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	first, err := local.OpenWorkspace(t.TempDir(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, first)
	var output bytes.Buffer
	if err := launch(t.Context(), []string{"-data", dir, "-vault", t.TempDir()}, &output, nil); !errors.Is(err, local.ErrLibrary) || output.Len() != 0 {
		t.Fatal("库被占用时不能唤醒或提示已启动", err)
	}
}
