package local

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func makeAlias(t *testing.T, dir, name, target string) {
	t.Helper()
	if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
}

func TestDataLeaseSurvivesLockRename(t *testing.T) {
	dir := t.TempDir()
	d := own(t, dir)
	defer release(t, d)
	if err := os.Rename(filepath.Join(dir, leaseName), filepath.Join(dir, "old.lock")); err != nil {
		t.Fatal(err)
	}
	if other, err := OpenData(dir); err == nil {
		release(t, other)
		t.Fatal("锁文件改名后同一目录拥有两个执行者")
	} else if !errors.Is(err, ErrInUse) {
		t.Fatal(err)
	}
}

func TestDataRejectsReadOnlyPrivate(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "private"), 0500); err != nil {
		t.Fatal(err)
	}
	if d, err := OpenData(dir); err == nil {
		release(t, d)
		t.Fatal("接管了只读私有区")
	}
}

func checkNewPermissions(t *testing.T, path string) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0700 {
		t.Fatal("新建私有区未限制访问")
	}
}

func recordPermissions(t *testing.T, path string) func() {
	t.Helper()
	return func() {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0755 {
			t.Fatal("拒绝时改动了原有权限")
		}
	}
}

func TestDataLeaseUsesLockedDirectory(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "leased")
	next := filepath.Join(tmp, "active")
	moved := filepath.Join(tmp, "moved")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	running := own(t, next)
	defer release(t, running)
	parent := testRoot(t, dir)
	lock, err := acquire(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, dir); err != nil {
		t.Fatal(err)
	}
	private, err := openPrivate(parent, true)
	if err != nil {
		t.Fatal(err)
	}
	defer private.Close()
	a, err := running.private.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	b, err := private.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(a, b) {
		t.Fatal("持锁根移动后打开了另一个实例的私有区")
	}
	original, err := os.Stat(filepath.Join(moved, "private"))
	if err != nil || !os.SameFile(b, original) {
		t.Fatal("未使用实际持锁的目录")
	}
}
