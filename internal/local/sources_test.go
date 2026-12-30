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

func TestSourcesAliasExclusion(t *testing.T) {
	if root := os.Getenv("ZHINIAN_TEST_SECOND_ROOT"); root != "" {
		d := own(t, root)
		defer release(t, d)
		if _, err := d.OpenSources(os.Getenv("ZHINIAN_TEST_SHARED_SOURCES"), false); !errors.Is(err, ErrInUse) {
			t.Fatal("别名未命中原实例的资料库锁")
		}
		return
	}
	tmp := t.TempDir()
	t.Setenv("LOCALAPPDATA", tmp)
	shared := filepath.Join(tmp, "shared")
	if err := os.Mkdir(shared, 0700); err != nil {
		t.Fatal(err)
	}
	makeAlias(t, tmp, "alias", "shared")
	alias := filepath.Join(tmp, "alias")
	first := own(t, filepath.Join(tmp, "one"))
	second := filepath.Join(tmp, "two")
	s, err := first.OpenSources(shared, false)
	if err != nil || len(s.Identity()) != 64 {
		release(t, first)
		t.Fatal("未打开独立资料库", err)
	}
	// 另一个真实进程以不同的数据根、经目录别名竞争。验证锁不依赖数据根或路径文本。
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	// 启动器可能重定向应用数据目录。同一个库不能因此获得两把互不相干的锁。
	for _, base := range []string{tmp, t.TempDir()} {
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestSourcesAliasExclusion$")
		cmd.Env = []string{"ZHINIAN_TEST_SECOND_ROOT=" + second, "ZHINIAN_TEST_SHARED_SOURCES=" + alias, "LOCALAPPDATA=" + base}
		if err := cmd.Run(); err != nil {
			release(t, first)
			t.Fatal("另一个进程没有按同一库互斥，重定向应用数据目录", base != tmp, err)
		}
	}
	release(t, first)
	next := own(t, second)
	defer release(t, next)
	after, err := next.OpenSources(alias, false)
	if err != nil || after.Identity() != s.Identity() {
		t.Fatal("释放后未能按同一身份接管", err)
	}
	if children, err := os.ReadDir(shared); err != nil || len(children) != 0 {
		t.Fatal("把运行文件放进了用户资料库")
	}
}

func TestSourcesAtDataRoot(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	d := own(t, dir)
	defer release(t, d)
	if _, err := d.OpenSources("", false); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("查询不能创建丢失的资料库", err)
	}
	s, err := d.OpenSources("", true)
	if err != nil {
		t.Fatal(err)
	}
	expected := filepath.Join(dir, "sources")
	if fi, err := os.Stat(expected); err != nil || !fi.IsDir() {
		t.Fatal("缺省资料库不是独立子目录")
	}
	again, err := d.OpenSources("", false)
	if err != nil || s != again {
		t.Fatal("同一入口未复用原锁")
	}
	if _, err := d.OpenSources(t.TempDir(), false); err == nil {
		t.Fatal("运行期重新解释资料库根")
	}
}

func TestSourcesRejectOverlap(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	path := filepath.Join(temp, "user")
	d := own(t, path)
	defer release(t, d)
	for _, sub := range []string{"vault", "backup", "private/scratch"} {
		if err := os.Mkdir(filepath.Join(path, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	makeAlias(t, temp, "hidden", filepath.Join("user", "private"))
	for _, root := range []string{temp, path, filepath.Join(path, "private"), filepath.Join(path, "private", "scratch"), filepath.Join(temp, "hidden"), filepath.Join(path, "vault"), filepath.Join(path, "backup"), filepath.Join(temp, "missing")} {
		if _, err := d.OpenSources(root, true); err == nil {
			t.Fatal("误接管重叠、跳转或未创建的自选目录")
		}
	}
	if _, err := os.Stat(filepath.Join(temp, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("创建了未确认的路径")
	}
	// 仅通过用户显式指定的资料库根才可进入别名。默认目录不可由外部链接重定向到其他位置。
	makeAlias(t, path, "sources", "vault")
	if _, err := d.OpenSources("", true); err == nil {
		t.Fatal("默认资料库重定向")
	}
}

func TestSourcesBindingChanges(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	for _, dir := range []string{"old", "new"} {
		if err := os.Mkdir(filepath.Join(tmp, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	makeAlias(t, tmp, "alias", "old")
	d := own(t, filepath.Join(tmp, "data"))
	defer release(t, d)
	alias := filepath.Join(tmp, "alias")
	s, err := d.OpenSources(alias, false)
	if err != nil {
		t.Fatal(err)
	}
	// 模拟库外暂存不在已批准的卷上，不能退回库内暂存。
	s.key.volume++
	if err := s.verify(); err == nil {
		t.Error("忽略卷不符")
	}
	s.key.volume--
	if err := os.Rename(alias, filepath.Join(tmp, "prior")); err != nil {
		t.Fatal(err)
	}
	makeAlias(t, tmp, "alias", "new")
	if _, err := d.OpenSources("", false); err == nil {
		t.Error("显式指定的别名重定向后仍按原选择落盘")
	}
}
