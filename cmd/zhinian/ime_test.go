package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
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

func TestLaunchIMEDemo(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data, vault, dest := t.TempDir(), t.TempDir(), t.TempDir()
	args := []string{"-ime-demo", "-data", data, "-vault", vault, "-ime-export", dest}
	for _, bad := range [][]string{args[:1], args[:3], args[:5], append(slices.Clone(args), "-sources", t.TempDir()), append(slices.Clone(args), "-backup", t.TempDir())} {
		var out bytes.Buffer
		ctx, stop := context.WithCancel(t.Context())
		stop()
		if err := launch(ctx, bad, &out, nil); err == nil || out.Len() != 0 {
			t.Fatal("隔离试用缺少独立目录或夹带其他业务目录")
		}
	}
	var out bytes.Buffer
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	called := false
	err := launch(ctx, args, &out, func(string) error { called = true; stop(); return nil })
	if err != nil || !called || bytes.Contains(out.Bytes(), []byte(vault)) || bytes.Contains(out.Bytes(), []byte("重庆银行")) {
		t.Fatal("未能安全启动合成试用", err)
	}
}

func TestLaunchPreviewOnly(t *testing.T) {
	data := t.TempDir()
	runArgs := []string{"-data", data, "-preview-only"}
	for _, bad := range [][]string{append(slices.Clone(runArgs), "-ime-demo", "-vault", t.TempDir(), "-ime-export", t.TempDir()), {"-data", data, "-preview-only=live"}} {
		ctx, stop := context.WithCancel(t.Context())
		stop()
		var out bytes.Buffer
		if e := launch(ctx, bad, &out, nil); e == nil || out.Len() != 0 {
			t.Fatal("接受互斥或未定义的启动模式")
		}
	}
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	var out bytes.Buffer
	opened := false
	e := launch(ctx, runArgs, &out, func(string) error {
		opened = true
		defer stop()
		var duplicate bytes.Buffer
		if err := launch(ctx, runArgs, &duplicate, nil); err == nil || duplicate.Len() != 0 {
			t.Error("无法核实运行模式时仍转交旧实例")
		}
		return nil
	})
	if e != nil || !opened {
		t.Fatal("未启动只预览模式", e)
	}
}

// 第二次启动不能把明确要求离线的用户转交给同一数据根上的普通实例。
func TestLaunchOfflineDoesNotActivateOrdinary(t *testing.T) {
	data, vault, export := t.TempDir(), t.TempDir(), t.TempDir()
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	var out bytes.Buffer
	called := false
	err := launch(ctx, []string{"-data", data}, &out, func(string) error {
		called = true
		defer stop()
		for _, args := range [][]string{{"-preview-only"}, {"-ime-demo", "-vault", vault, "-ime-export", export}} {
			var second bytes.Buffer
			if e := launch(ctx, append(args, "-data", data, "-no-browser"), &second, nil); e == nil || second.Len() != 0 {
				t.Error("离线启动转交给模式未知的旧实例", args[0])
			}
		}
		return nil
	})
	if err != nil || !called {
		t.Fatal("普通实例没有启动", err)
	}
}
