package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

func TestLaunchIMETwice(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	checkLaunches(t, true, true, 0, "-ime-export", t.TempDir())
}

func TestLaunchIME(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data, backup, dest := t.TempDir(), t.TempDir(), t.TempDir()
	for _, bad := range []string{"", data, backup, filepath.Join(dest, "不存在")} {
		var out bytes.Buffer
		ctx, stop := context.WithCancel(t.Context())
		stop()
		if err := launch(ctx, []string{"-data", data, "-backup", backup, "-ime-export", bad}, &out, nil); err == nil || out.Len() != 0 {
			t.Fatal("接受不明确或不独立的导出目标")
		}
	}
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	var out bytes.Buffer
	called := false
	err := launch(ctx, []string{"-data", data, "-backup", backup, "-ime-export", dest}, &out, func(string) error {
		called = true
		defer stop()
		if d, err := local.OpenWorkspaceWithBackup(t.TempDir(), "", "", dest); err == nil {
			d.Close()
			t.Fatal("目标未独占")
		}
		return nil
	})
	if err != nil || !called || bytes.Contains(out.Bytes(), []byte(dest)) {
		t.Fatal("专用目录未能安全启动", err)
	}
	if list, err := os.ReadDir(dest); err != nil || len(list) != 0 {
		t.Fatal("未确认导出就写了文件")
	}
}
