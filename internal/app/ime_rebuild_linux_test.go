package app

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// 只观察测试刚保存的合成快照，直接验证重启和重建不打开已撤回读权的正文。
func TestIMERebuildNoOpen(t *testing.T) {
	root := t.TempDir()
	a := openApp(t, root)
	first, second, _ := imeRestricted(t, a)
	a.Stop()
	closeApp(t, a)
	path := filepath.Join(root, "private", "ime", "version-"+second.Grant, "1.json")
	fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	if _, err := syscall.InotifyAddWatch(fd, path, syscall.IN_OPEN|syscall.IN_ACCESS|syscall.IN_MODIFY|syscall.IN_MOVE_SELF|syscall.IN_DELETE_SELF); err != nil {
		t.Fatal(err)
	}
	a = openApp(t, root)
	defer closeApp(t, a)
	defer a.Stop()
	rebuildIME(t, a, 2, first, openVersion(t, a, first).Rows)
	var events [1024]byte
	if n, err := syscall.Read(fd, events[:]); !errors.Is(err, syscall.EAGAIN) || n > 0 {
		t.Fatal("撤权的合成快照被访问", err)
	}
	// 正对照确保当前文件系统确实报告打开操作。
	openVersion(t, a, allowVersion(t, a, 2))
	if n, err := syscall.Read(fd, events[:]); err != nil || n <= 0 {
		t.Fatal("未检测到测试对照打开", err)
	}
}

// Linux 允许移动仍打开的目标。挂载失联期间发现的旧确认不能在原目录移回后复用。
func TestIMEExportDetachedTargetInvalidates(t *testing.T) {
	a, _, root := exportFixture(t)
	one, _ := saveIMESamples(t, a)
	_, c := exportOffer(t, a, exportQuery(t, a, one, "first", ""))
	away := filepath.Join(t.TempDir(), "away")
	if err := os.Rename(root, away); err != nil {
		t.Fatal(err)
	}
	if p := exportPanel(t, a); p.Blocked != "unavailable" {
		t.Fatal("挂载失联未停用")
	}
	if err := os.Rename(away, root); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SubmitIMEExport(t.Context(), c); err == nil {
		t.Fatal("恢复同一目标后仍沿用失效确认")
	}
	expectEmptyIME(t, root)
}
