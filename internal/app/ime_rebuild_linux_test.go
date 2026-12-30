package app

import (
	"errors"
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
