package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

func TestAPITestArguments(t *testing.T) {
	review := strings.Repeat("b", 64)
	for _, args := range [][]string{{"setup"}, {"check"}, {"send", review}} {
		if !validAPITest(args) {
			t.Fatal("拒绝了合法的测试参数")
		}
	}
	base := t.TempDir()
	t.Setenv("LOCALAPPDATA", base)
	for _, args := range [][]string{nil, {"send"}, {"send", ""}, {"send", "ZHINIAN-OFFLINE-TEST"},
		{"send", review, "自定义问题"}, {"setup", "-data", base}, {"check", "-ime-demo"}, {"unknown"}} {
		var out bytes.Buffer
		if validAPITest(args) || launch(t.Context(), append([]string{"-api-test"}, args...), &out, nil) == nil || out.Len() != 0 {
			t.Fatal("非法参数启动了程序或回显了输入")
		}
	}
	if files, err := os.ReadDir(base); err != nil || len(files) != 0 {
		t.Fatal("拒绝参数后创建了数据根")
	}
}

func TestAPITestDirectory(t *testing.T) {
	base := t.TempDir()
	if _, err := apiTestDirectory("", true); err == nil {
		t.Fatal("缺失本机目录时回落到了工作目录")
	}
	if _, err := apiTestDirectory(base, false); err == nil {
		t.Fatal("未配置时检查不应自动建目录")
	}
	dir, err := apiTestDirectory(base, true)
	if err != nil || dir != filepath.Join(base, "Zhinian-ApiTest") {
		t.Fatal("未使用独立测试目录", err)
	}
	again, err := apiTestDirectory(base, false)
	if err != nil || dir != again {
		t.Fatal("没有复用原测试目录")
	}
	if _, err = os.Stat(filepath.Join(base, "Zhinian")); !os.IsNotExist(err) {
		t.Fatal("试调触碰了日用目录")
	}
	if err = launch(t.Context(), []string{"-api-test", "check", "-data", dir}, io.Discard, nil); err == nil {
		t.Fatal("检查接受了指定数据根")
	}
}

func TestAPITestDirectoryLink(t *testing.T) {
	base := t.TempDir()
	daily := filepath.Join(base, "Zhinian")
	if err := os.Mkdir(daily, 0700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		// 使用临时目录内的固定名称，目录联接无需启用开发者模式。
		cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", "Zhinian-ApiTest", "Zhinian")
		cmd.Dir = base
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
	} else if err := os.Symlink(daily, filepath.Join(base, "Zhinian-ApiTest")); err != nil {
		t.Fatal(err)
	}
	for _, setup := range []bool{false, true} {
		if _, err := apiTestDirectory(base, setup); err == nil {
			t.Fatal("测试目录可以指向日用数据")
		}
	}
}

func TestAPITestOutput(t *testing.T) {
	var result app.ServiceProbeResult
	result.Usage.Count = 1
	result.Usage.Input.Known = "0"
	result.Usage.Output.Missing = 1
	result.Usage.Total.Known = "31"
	var out bytes.Buffer
	if err := reportAPITest(&out, result); err == nil || !strings.Contains(out.String(), "不符") {
		t.Fatal("回答不匹配仍返回成功")
	}
	out.Reset()
	result.Matched = true
	if err := reportAPITest(&out, result); err != nil || !strings.Contains(out.String(), "输入 0，输出 未知，总计 31") {
		t.Fatal("未区分已知零与缺失用量")
	}
}
