package local

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestPinnedMarkdownWindows(t *testing.T) {
	if len(os.Args) == 4 && os.Args[2] == "--" && os.Args[3] == "pinned-child" {
		raw, err := io.ReadAll(io.LimitReader(os.Stdin, 4096))
		if err != nil || len(raw) == 4096 || !filepath.IsAbs(string(raw)) || filepath.Base(string(raw)) != "笔记.md" {
			t.Fatal("缺少父测试管道")
		}
		file := string(raw)
		// 只用父测试新建的文件。第二进程不共享 Go 锁，能检出只在进程内互斥的错误。
		dir := filepath.Dir(file)
		alt := filepath.Join(dir, "new.md")
		if err := os.WriteFile(alt, []byte("替换"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("改写"), 0600); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			t.Fatal("没有拒绝外部写入")
		}
		for _, err := range []error{os.Rename(file, file+".old"), os.Rename(alt, file), os.Rename(dir, dir+"-moved")} {
			if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
				t.Fatal("未阻止文件或目录移动")
			}
		}
		return
	}
	v, n, file := pinFixture(t)
	p, _, err := v.PinMarkdown(t.Context(), n.Path, n.Base)
	if err != nil {
		t.Fatal("无法取得原件保护", err)
	}
	defer p.Close()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestPinnedMarkdownWindows$", "--", "pinned-child")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Env = []string{}
	cmd.Stderr, cmd.Stdout = os.Stderr, os.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_, err = io.WriteString(stdin, file)
	if err := errors.Join(err, stdin.Close(), cmd.Wait()); err != nil || !p.Valid() {
		t.Fatal("跨进程保护未生效", err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	w, err := os.OpenFile(file, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal("保护未释放", err)
	}
	defer w.Close()
	if p, _, err := v.PinMarkdown(t.Context(), n.Path, n.Base); err == nil || p != nil {
		t.Fatal("其他写者在场时未停下")
	}
}
