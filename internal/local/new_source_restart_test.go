package local

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"testing"
	"time"
)

// 直接在组件的真实落盘边界停下。特别覆盖改名已成功、还没机会写回执的窗口。
func pausePublication(t *testing.T, dir, at string) {
	t.Helper()
	d := own(t, dir)
	defer release(t, d)
	s, err := d.OpenSources("", true)
	if err != nil {
		t.Fatal(err)
	}
	w := SourceWrite{Operation: "O1", Root: s.Identity(), Record: digest([]byte("合成记录")), Path: "example/C1/对话.md"}
	if at == "plan" {
		c, err := s.creation(w, originalText)
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatal("现场意外存在")
		}
		if err = s.plan(&c); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := s.StageNew(w, originalText); err != nil {
			t.Fatal(err)
		}
		if at == "attempt" || at == "move" || at == "legacy" {
			c, err := s.creation(w, originalText)
			if err != nil {
				t.Fatal(err)
			}
			if at != "legacy" {
				if err := d.sourceAttempt(w.Operation, c, true); err != nil {
					t.Fatal(err)
				}
			}
			if at == "attempt" {
				pauseAtBoundary(t)
				return
			}
			area, err := d.area("staging", false)
			if err != nil {
				t.Fatal(err)
			}
			target, _, err := s.folder(w, false)
			if err != nil {
				t.Fatal(err)
			}
			if err := moveNew(area, c.Temp, target.Root, path.Base(w.Path)); err != nil {
				t.Fatal(err)
			}
		}
	}
	pauseAtBoundary(t)
}

func pauseAtBoundary(t *testing.T) {
	t.Helper()
	fmt.Println("ready")
	if _, err := io.ReadFull(os.Stdin, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
}

func TestNewSourceKillAndRepair(t *testing.T) {
	if root := os.Getenv("ZHINIAN_TEST_CREATE"); root != "" {
		pausePublication(t, root, os.Getenv("ZHINIAN_TEST_AT"))
		return
	}
	for _, at := range []string{"plan", "stage", "attempt", "move", "legacy"} {
		t.Run(at, func(t *testing.T) {
			root := t.TempDir()
			killAtBoundary(t, "TestNewSourceKillAndRepair", "ZHINIAN_TEST_CREATE", root, at)
			s, w := openForWrite(t, root)
			file := filepath.Join(root, "sources", w.Path)
			var before os.FileInfo
			moved := at == "move" || at == "legacy"
			if moved {
				// 在修复前从句柄取身份，避免 Windows 把后来同名的文件也当成原件。
				f, err := os.Open(file)
				if err != nil {
					t.Fatal(err)
				}
				before, err = f.Stat()
				if err := errors.Join(err, f.Close()); err != nil {
					t.Fatal(err)
				}
			} else if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("中断位置与现场不符")
			}
			mark, markErr := s.data.ReadSnapshot("sourceattempts", w.Operation)
			if at == "attempt" || at == "move" {
				if markErr != nil || mark.Revision != 1 {
					t.Fatal("未保存发布尝试")
				}
			} else if !errors.Is(markErr, os.ErrNotExist) {
				t.Fatal("非发布步骤产生了标记")
			}
			_, decision, proofErr := s.data.Publication(w, originalText)
			if decision != "" || (proofErr != nil) != moved {
				t.Fatal("未区分暂存尚在和暂存消失的未确认现场", proofErr)
			}
			if err := s.StageNew(w, originalText); err != nil {
				t.Fatal(err)
			}
			if _, err := s.PublishNew(w, originalText, "G1"); err != nil {
				t.Fatal(err)
			}
			assertText(t, file, originalText)
			after, err := os.Stat(file)
			if err != nil || moved && !os.SameFile(before, after) {
				t.Fatal("重复发布了已经改名的原文")
			}
			snap, err := s.data.ReadSnapshot("writes", w.Operation)
			if err != nil || snap.Revision != 3 {
				t.Fatal("没有完整补齐回执")
			}
		})
	}
}

// 绕过上层预检直接测试最后一步。系统调用本身必须拒绝覆盖，不能靠先查存在再改名。
func TestNewSourceExclusiveMove(t *testing.T) {
	dir := t.TempDir()
	s, w := openForWrite(t, dir)
	if err := s.StageNew(w, originalText); err != nil {
		t.Fatal(err)
	}
	c, err := s.creation(w, originalText)
	if err != nil {
		t.Fatal(err)
	}
	area, err := s.data.area("staging", false)
	if err != nil {
		t.Fatal(err)
	}
	target, _, err := s.folder(w, false)
	if err != nil {
		t.Fatal(err)
	}
	manual := []byte("先到的人工版本")
	if err := target.WriteFile(path.Base(w.Path), manual, 0600); err != nil {
		t.Fatal(err)
	}
	if err := moveNew(area, c.Temp, target.Root, path.Base(w.Path)); err == nil {
		t.Fatal("发生覆盖")
	}
	if err := errors.Join(area.Close(), target.Close()); err != nil {
		t.Fatal(err)
	}
	assertText(t, filepath.Join(dir, "sources", w.Path), manual)
	assertText(t, filepath.Join(dir, "private", "staging", c.Temp), originalText)
}

// 只有子进程明确到达指定边界，父进程才会强停它。异常退出不能算作验证成功。
func killAtBoundary(t *testing.T, test, key, root, at string) {
	t.Helper()
	cache := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^"+test+"$")
	cmd.Env = []string{key + "=" + root, "ZHINIAN_TEST_AT=" + at, "LOCALAPPDATA=" + cache}
	if _, err := cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			// 测试提前失败时尽力回收阻塞的子进程。
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	scan := bufio.NewScanner(out)
	if !scan.Scan() || scan.Text() != "ready" {
		t.Fatal("子进程没有抵达指定边界")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("子进程未被强停")
	}
}
