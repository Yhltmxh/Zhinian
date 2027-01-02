package local

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceFailureReasons(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	held, err := OpenWorkspace(t.TempDir(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer release(t, held)
	for _, tc := range []struct{ vault, want string }{
		{filepath.Join(dir, "missing"), "不存在"},
		{dir, "已被其他实例占用"},
	} {
		d, err := OpenWorkspace(t.TempDir(), tc.vault, "")
		if d != nil {
			release(t, d)
		}
		if !errors.Is(err, ErrLibrary) || errors.Is(err, ErrInUse) || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), dir) {
			t.Error("未隔离挂库失败类型、启动信号和本机路径", tc.want)
		}
		// 退出时的附带关闭错误可含路径，启动窗口只能使用前面确定的失败分类。
		joined := errors.Join(err, &os.PathError{Op: "close", Path: dir, Err: os.ErrPermission})
		if message := LibraryFailure(joined).Error(); !strings.Contains(message, tc.want) || strings.Contains(message, dir) {
			t.Error("附带的系统错误改变了用户提示或暴露了路径")
		}
	}
}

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
