package local

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func own(t *testing.T, path string) *Data {
	t.Helper()
	d, err := OpenData(path)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func release(t *testing.T, d *Data) {
	t.Helper()
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDataLease(t *testing.T) {
	// 两个真实子进程同时开始，赢家一直占有句柄，直至父进程强制结束它。
	if dir := os.Getenv("ZHINIAN_TEST_LOCK"); dir != "" {
		if _, err := io.ReadFull(os.Stdin, make([]byte, 1)); err != nil {
			t.Fatal(err)
		}
		d, err := OpenData(dir)
		if errors.Is(err, ErrInUse) {
			fmt.Println("busy")
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		defer release(t, d)
		fmt.Println("held")
		if _, err := io.ReadFull(os.Stdin, make([]byte, 1)); err != nil {
			t.Fatal(err)
		}
		return
	}
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "data")
	alias := filepath.Join(tmp, "alias")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	makeAlias(t, tmp, "alias", "data")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var children []*exec.Cmd
	var inputs []io.WriteCloser
	var outputs []*bufio.Scanner
	for _, path := range []string{dir, alias} {
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestDataLease$")
		cmd.Env = append(os.Environ(), "ZHINIAN_TEST_LOCK="+path)
		input, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		output, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		children = append(children, cmd)
		inputs = append(inputs, input)
		outputs = append(outputs, bufio.NewScanner(output))
		t.Cleanup(func() {
			if cmd.ProcessState == nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		})
	}
	for _, input := range inputs {
		if _, err := input.Write([]byte{1}); err != nil {
			t.Fatal(err)
		}
	}
	winner := -1
	for i, output := range outputs {
		if !output.Scan() {
			t.Fatal("子进程未报告竞争结果", output.Err())
		}
		switch output.Text() {
		case "held":
			if winner >= 0 {
				t.Fatal("两个进程都获得了同一个数据目录")
			}
			winner = i
		case "busy":
			if err := children[i].Wait(); err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatal("竞争结果无法识别")
		}
	}
	if winner < 0 {
		t.Fatal("没有执行者")
	}
	if _, err := OpenData(dir); !errors.Is(err, ErrInUse) {
		t.Fatal("未拒绝第三个实例")
	}
	release(t, own(t, filepath.Join(tmp, "other")))
	if err := children[winner].Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := children[winner].Wait(); err == nil {
		t.Fatal("未强停")
	}
	// 上个进程没有执行 Close。新实例仍应能接管。
	release(t, own(t, alias))
	release(t, own(t, dir))
}

func TestDataRejectsRedirect(t *testing.T) {
	for _, component := range []string{"private", ".zhinian.lock"} {
		t.Run(component, func(t *testing.T) {
			dir := t.TempDir()
			if component == "private" {
				if err := os.Mkdir(filepath.Join(dir, "other"), 0700); err != nil {
					t.Fatal(err)
				}
				makeAlias(t, dir, component, "other")
			} else {
				path := filepath.Join(dir, "other")
				if err := os.WriteFile(path, []byte("保留"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Link(path, filepath.Join(dir, component)); err != nil {
					t.Fatal(err)
				}
			}
			if d, err := OpenData(dir); err == nil {
				release(t, d)
				t.Fatal("重定向的私有目录或硬链接锁文件被接受")
			}
			if component == "private" {
				entries, err := os.ReadDir(filepath.Join(dir, "other"))
				if err != nil || len(entries) > 0 {
					t.Fatal("改动了目录别名的目标")
				}
			} else if data, err := os.ReadFile(filepath.Join(dir, "other")); err != nil || string(data) != "保留" {
				t.Fatal("触碰了硬链接的源文件")
			}
		})
	}
	if d, err := OpenData(""); err == nil {
		release(t, d)
		t.Fatal("空路径不得回退到当前目录")
	}
}

func TestPrivateAccess(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "private")
	// 现成的公共目录不能直接接管，也不能擅自收紧它的权限。
	if err := os.Mkdir(path, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0755); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if d, err := OpenData(dir); err == nil {
		release(t, d)
		t.Fatal("接受了开放的私有区")
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
		t.Fatal("接管时修改了用户目录")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	release(t, own(t, dir))
	fi, err := os.Stat(path)
	if err != nil || !privateAccess(path, fi) {
		t.Fatal("新建私有区未限制访问")
	}
}
