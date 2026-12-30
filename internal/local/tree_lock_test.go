package local

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// 挂载前后的进程都能看到同一组真实目录。重点检查在创建运行文件之前就拒绝，
// 以及持有下层目录时反向选择祖先也不能成功。
func TestWorkspaceTreeExclusion(t *testing.T) {
	for _, role := range []string{"data", "vault", "sources"} {
		for _, other := range []string{"data", "vault", "sources"} {
			for _, order := range []string{"same", "below", "above"} {
				t.Run(role+"-"+other+"-"+order, func(t *testing.T) {
					t.Setenv("LOCALAPPDATA", t.TempDir())
					tmp := t.TempDir()
					upper := filepath.Join(tmp, "base")
					lower := filepath.Join(upper, "child")
					if err := os.MkdirAll(lower, 0700); err != nil {
						t.Fatal(err)
					}
					makeAlias(t, tmp, "alias", "base")
					first, second := upper, filepath.Join(tmp, "alias")
					if order == "above" {
						first = lower
					}
					if order == "below" {
						second = filepath.Join(second, "child")
					}
					open := func(role, path string) (*Data, error) {
						switch role {
						case "vault":
							return OpenWorkspace(t.TempDir(), path, "")
						case "sources":
							return OpenWorkspace(t.TempDir(), "", path)
						}
						return OpenData(path)
					}
					current, err := open(role, first)
					if err != nil {
						t.Fatal(err)
					}
					next, err := open(other, second)
					if err == nil {
						release(t, next)
						t.Error("两个活动目录重叠")
					}
					if role == "data" && other == "data" && order == "same" && !errors.Is(err, ErrInUse) {
						t.Error("不能唤醒原实例")
					}
					if other == "data" && (order != "same" || role != "data") {
						if _, err := os.Lstat(filepath.Join(second, leaseName)); !errors.Is(err, os.ErrNotExist) {
							t.Error("冲突的根留下了运行文件")
						}
					}
					release(t, current)
					// 同角色换实例后必须释放全部层级，不妨碍仍在其他位置工作的实例。
					again, err := open(role, first)
					if err != nil {
						t.Fatal("退出后仍被占用", err)
					}
					release(t, again)
				})
			}
		}
	}
}

func TestWorkspaceRejectsNewDataInsideHeldLibrary(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	d, err := OpenWorkspace(t.TempDir(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer release(t, d)
	if second, err := OpenData(filepath.Join(dir, "new", "child")); err == nil {
		release(t, second)
		t.Fatal("在运行中的主库内补建了数据目录")
	}
	if names, err := os.ReadDir(dir); err != nil || len(names) != 0 {
		t.Fatal("补建中止前修改了主库")
	}
}

func TestWorkspaceRejectsOtherPrivateArea(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	d := own(t, dir)
	defer release(t, d)
	other := own(t, t.TempDir())
	defer release(t, other)
	if _, err := other.OpenSources(filepath.Join(dir, "private"), false); err == nil {
		t.Fatal("把其他实例私有区当作资料库")
	}
}

// 独立进程用另一应用数据目录，既不能按另一个角色占据同一根，也不能在其下建运行目录。
func TestLibraryBlocksForeignStartup(t *testing.T) {
	if root := os.Getenv("ZHINIAN_TEST_LIBRARY_ROOT"); root != "" {
		for _, dir := range []string{root, filepath.Join(root, "new", "data")} {
			if d, err := OpenData(dir); err == nil {
				release(t, d)
				t.Fatal("把活动库作为数据根")
			}
		}
		return
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "shared")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	makeAlias(t, tmp, "alias", "shared")
	d, err := OpenWorkspace(t.TempDir(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer release(t, d)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestLibraryBlocksForeignStartup$")
	cmd.Env = []string{"ZHINIAN_TEST_LIBRARY_ROOT=" + filepath.Join(tmp, "alias"), "LOCALAPPDATA=" + t.TempDir()}
	if err := cmd.Run(); err != nil {
		t.Fatal("另一进程越界启动", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Error("另一进程在库内留下运行文件")
	}
}
