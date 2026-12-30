package archive

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 让子进程停在业务映射与实际文件之间。进程保持所有真实锁，直到父进程强停。
func waitAfterArchiveStep(t *testing.T, root, step string) {
	t.Helper()
	a := openArchive(t, root)
	in := exampleInput()
	if strings.HasPrefix(step, "delta-") {
		saveVersion(t, a, chatInput(), "4")
		in = extend(chatInput(), "新附的证据")
	}
	r := request(t, a, in, "1")
	if strings.HasSuffix(step, "file") {
		beforeMapping(t, a, r)
	} else {
		ref := mustRef(t, r.Input)
		if _, err := a.reserve(t.Context(), r, ref); err != nil {
			t.Fatal(err)
		}
	}
	fmt.Println("ready")
	if _, err := io.ReadFull(os.Stdin, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
}

func TestKillBeforeArchiveMapping(t *testing.T) {
	if dir := os.Getenv("ZHINIAN_TEST_ARCHIVE"); dir != "" {
		waitAfterArchiveStep(t, dir, os.Getenv("ZHINIAN_TEST_BOUNDARY"))
		return
	}
	for _, step := range []string{"evidence", "file", "delta-evidence", "delta-file"} {
		t.Run(step, func(t *testing.T) {
			dir, cache := t.TempDir(), t.TempDir()
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, exe, "-test.run=^TestKillBeforeArchiveMapping$")
			cmd.Env = []string{"ZHINIAN_TEST_ARCHIVE=" + dir, "ZHINIAN_TEST_BOUNDARY=" + step,
				"TMPDIR=" + cache, "TEMP=" + cache, "TMP=" + cache, "LOCALAPPDATA=" + cache}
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
				// 仅在测试提前退出时尽力回收。成功路径明确核对强停及退出状态。
				if cmd.ProcessState == nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
			})
			lines := bufio.NewScanner(out)
			if !lines.Scan() || lines.Text() != "ready" {
				t.Fatal("未到达指定交接点")
			}
			if err := cmd.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Wait(); err == nil {
				t.Fatal("子进程并未被强停")
			}

			a := openArchive(t, dir)
			in := exampleInput()
			delta := strings.HasPrefix(step, "delta-")
			confirmed := strings.HasSuffix(step, "file")
			expectedFiles := 1
			if delta {
				in = extend(chatInput(), "新附的证据")
				expectedFiles = 2
			}
			ref := mustRef(t, in)
			name := filepath.Join(dir, "sources", ref.write("", delta).Path)
			info, err := publishedInfo(name)
			if confirmed && err != nil || !confirmed && !errors.Is(err, os.ErrNotExist) {
				t.Fatal("强停时的文件状态不符")
			}
			snap, err := a.data.ReadSnapshot("archive", ref.slot(delta))
			if err != nil || snap.Revision != 1 {
				t.Fatal("未停在映射完成前", err)
			}
			next := in
			next.Location = "重导批次 · 6"
			result, err := a.Save(ctx, request(t, a, next, "2"))
			if err != nil || result.Reused != confirmed {
				t.Fatal("重导没有区分真实发布和未完成", err)
			}
			permit(t, a, policy.Read, ref, "3")
			got, err := a.Read(ctx, ref)
			if err != nil || got.Input.Location != in.Location || !slices.Equal(got.Input.Messages, in.Messages) {
				t.Fatal("时间、角色、位置或原话变化", err)
			}
			entries, err := os.ReadDir(filepath.Dir(name))
			if err != nil || len(entries) != expectedFiles {
				t.Fatal("重复创建了原文", err)
			}
			after, err := os.Stat(name)
			if err != nil || confirmed && !os.SameFile(info, after) {
				t.Fatal("已发布文件被替换", err)
			}
			body, err := os.ReadFile(name)
			if delta {
				if err != nil || !strings.Contains(string(body), "新附的证据") || strings.Contains(string(body), in.Messages[0].Text) {
					t.Fatal("强停后的增量缺少变化或重复发布旧原话")
				}
			} else if err != nil || !strings.Contains(string(body), in.Messages[0].At) || !strings.Contains(string(body), in.Messages[0].Text) {
				t.Fatal("阅读版缺少原始时间或缩进", err)
			}
		})
	}
}
