package local

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBackupTargetIsExplicitExclusiveAndOutside(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data, vault, sources, target := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	d, err := OpenWorkspaceWithBackup(data, vault, sources, target)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	dest, err := d.BackupDestination()
	if err != nil || dest.Name() != filepath.Base(target) || len(dest.Identity()) != 64 {
		t.Fatal("无法核实备份目标", err)
	}
	entries, err := os.ReadDir(target)
	if err != nil || len(entries) != 0 {
		t.Fatal("未曾批准备份就生成文件")
	}
	for _, dir := range []string{data, vault, sources, target} {
		if other, err := OpenWorkspaceWithBackup(t.TempDir(), "", "", dir); err == nil {
			other.Close()
			t.Fatal("已挂载的目录可再被当成备份目标")
		}
	}
	inside := filepath.Join(target, "子目录")
	if err := os.Mkdir(inside, 0700); err != nil {
		t.Fatal(err)
	}
	if other, err := OpenWorkspace(t.TempDir(), inside, ""); err == nil {
		other.Close()
		t.Fatal("目标内可以启动另一个主库")
	}
}

func TestRejectNestedBackupBeforeCreatingData(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	existing := t.TempDir()
	sub := filepath.Join(existing, "子目录")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(existing, "未创建")
	data := t.TempDir()
	for _, pair := range [][4]string{
		{child, "", "", existing}, {existing, "", "", existing}, {existing, "", "", sub},
		{data, existing, "", sub}, {data, sub, "", existing}, {data, "", existing, sub}, {data, "", sub, existing},
		{data, "", "", child},
	} {
		if d, err := OpenWorkspaceWithBackup(pair[0], pair[1], pair[2], pair[3]); err == nil {
			d.Close()
			t.Fatal("放行未挂载、重叠或嵌套的目标")
		}
	}
	if _, err := os.Stat(child); !os.IsNotExist(err) {
		t.Fatal("拒绝前已创建数据或备份目录")
	}
	d, err := OpenWorkspace(data, "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if dest, err := d.BackupDestination(); err == nil || dest != nil {
		t.Fatal("未指定目标却能发布")
	}
}

func TestBackupIdentityBindsDirectoryAndLocation(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data, base := t.TempDir(), t.TempDir()
	name := filepath.Join(base, "目标")
	if err := os.Mkdir(name, 0700); err != nil {
		t.Fatal(err)
	}
	get := func(path string) string {
		t.Helper()
		d, err := OpenWorkspaceWithBackup(data, "", "", path)
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		b, err := d.BackupDestination()
		if err != nil {
			t.Fatal(err)
		}
		return b.Identity()
	}
	before := get(name)
	if before != get(name) {
		t.Fatal("相同选择在重启后变化")
	}
	other := filepath.Join(base, "另一个位置")
	if err := os.Rename(name, other); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(name, 0700); err != nil {
		t.Fatal(err)
	}
	if before == get(other) || before == get(name) {
		t.Fatal("重定位和同名新目录不能沿用旧决定")
	}
}
