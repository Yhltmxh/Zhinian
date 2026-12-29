package local

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceThroughAlias(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := filepath.Join(tmp, "notes")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	makeAlias(t, tmp, "alias", "notes")
	for _, path := range []string{filepath.Join(tmp, "alias"), filepath.Join(tmp, "alias", "new", "child")} {
		if d, err := OpenWorkspace(path, root, ""); !errors.Is(err, ErrLibrary) || d != nil {
			if d != nil {
				release(t, d)
			}
			t.Error("经别名在主库内建数据根", err)
		}
		if items, err := os.ReadDir(root); err != nil || len(items) != 0 {
			t.Fatal("留下了运行文件")
		}
	}
}

func TestWorkspaceReleasesPartialLocks(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data, vault, sources := t.TempDir(), t.TempDir(), t.TempDir()
	d := own(t, t.TempDir())
	defer release(t, d)
	if _, err := d.OpenSources(sources, false); err != nil {
		t.Fatal(err)
	}
	if other, err := OpenWorkspace(data, vault, sources); other != nil || !errors.Is(err, ErrLibrary) || errors.Is(err, ErrInUse) {
		if other != nil {
			release(t, other)
		}
		t.Fatal("资料库冲突不应唤醒其他数据根", err)
	}
	retry, err := OpenWorkspace(data, vault, "")
	if err != nil {
		t.Fatal("挂载失败仍占用数据根或主库", err)
	}
	defer release(t, retry)
	if next, err := OpenWorkspace(data, "", ""); !errors.Is(err, ErrInUse) || next != nil {
		t.Fatal("同一数据根没有返回唤醒信号", err)
	}
}
