package local

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// 单独验证系统行为或构造恢复现场。应用侧只允许提交已经逐个锁定并核对的文件。
func replaceFile(target *os.Root, name string, work *os.Root) error {
	paths, err := replacementPaths(target, name, work, "B"+rand.Text())
	if err != nil {
		return err
	}
	return paths.apply()
}

// 临时副本和库外现场均由本次测试创建，仅允许当前用户访问。
func isolatedPair(t *testing.T) (target, work *os.Root) {
	t.Helper()
	parent, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { parent.Close() })
	makeDir := func(name string) *os.Root {
		if err := makePrivate(parent, name); err != nil {
			t.Fatal(err)
		}
		r, err := parent.OpenRoot(name)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { r.Close() })
		return r
	}
	return makeDir("副本"), makeDir("现场")
}

func putVersion(t *testing.T, dir *os.Root, name, body string) Baseline {
	t.Helper()
	if err := dir.WriteFile(name, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	b, err := proofOf(dir, name, int64(len(body)), true)
	if err != nil || b.Digest != digest([]byte(body)) {
		t.Fatal("未建立测试基线", err)
	}
	return b
}

func verifyVersion(t *testing.T, dir *os.Root, name, body string, expected Baseline) {
	t.Helper()
	b, err := proofOf(dir, name, int64(len(body)), true)
	if err != nil || b != expected {
		t.Fatal("版本身份或字节与预期不符", name, err)
	}
}

func TestWindowsReplaceRetainsBothActualFiles(t *testing.T) {
	const original = "\ufeff# 原版\r\n正文与批注"
	const proposed = "# 拟写\n保留原文"
	const note = "测试笔记.md"
	target, work := isolatedPair(t)
	before := putVersion(t, target, note, original)
	after := putVersion(t, work, "pending", proposed)
	if err := replaceFile(target, note, work); err != nil {
		t.Fatal("未完成同卷替换", err)
	}
	verifyVersion(t, target, note, proposed, after)
	verifyVersion(t, work, "actual", original, before)
	if err := missing(work, "pending"); err != nil {
		t.Fatal("暂存文件仍在原位", err)
	}
}

// 显式禁用共享写入和删除。普通的只读句柄在某些系统上允许其他程序替换。
func holdForReading(t *testing.T, dir *os.Root, name string) {
	t.Helper()
	path, err := windows.UTF16PtrFromString(filepath.Join(dir.Name(), name))
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := windows.CloseHandle(handle); err != nil {
			t.Error(err)
		}
	})
}

func TestWindowsReplaceRefusesCollisionOrBusyTarget(t *testing.T) {
	for _, busy := range []bool{false, true} {
		target, work := isolatedPair(t)
		note := "测试.md"
		before := putVersion(t, target, note, "原文")
		after := putVersion(t, work, "pending", "拟写")
		var unrelated Baseline
		if busy {
			holdForReading(t, target, note)
		} else {
			unrelated = putVersion(t, work, "actual", "抢先创建")
		}
		err := replaceFile(target, note, work)
		if err == nil || busy && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			t.Fatal("没有区分占用和备份冲突", busy, err)
		}
		verifyVersion(t, target, note, "原文", before)
		verifyVersion(t, work, "pending", "拟写", after)
		if !busy {
			verifyVersion(t, work, "actual", "抢先创建", unrelated)
		}
	}
}

func TestWindowsReplaceRequiresExistingLocalNote(t *testing.T) {
	for _, name := range []string{"缺失.md", "子目录/目标.md", "../其他.md", ".秘密.md", "目录", "笔记.md:隐藏.md", "NUL.md", "附件.txt"} {
		target, work := isolatedPair(t)
		proposed := putVersion(t, work, "pending", "新内容")
		if err := replaceFile(target, name, work); err == nil {
			t.Fatal("接受了缺失或不受支持的文件名")
		}
		verifyVersion(t, work, "pending", "新内容", proposed)
		if err := missing(work, "actual"); err != nil {
			t.Fatal("意外产生替换备份")
		}
	}
}
