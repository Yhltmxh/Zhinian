package local

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var replaceFileW = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")

// 在释放暂存文件的读锁前备好系统参数。目录句柄由同一次提交持有。
type swapPaths struct {
	to, from, backup *uint16
	work             *os.Root
	capture          string
}

func replacementPaths(target *os.Root, name string, work *os.Root, capture string) (swapPaths, error) {
	if !captureName(capture) || !visibleName(name) || !strings.EqualFold(filepath.Ext(name), ".md") || filepath.Base(name) != name {
		return swapPaths{}, errUnsafe
	}
	if err := checkParent(work); err != nil {
		return swapPaths{}, err
	}
	if err := missing(work, "actual"); err != nil {
		return swapPaths{}, err
	}
	to, err := windows.UTF16PtrFromString(`\\?\` + filepath.Join(target.Name(), name))
	if err != nil {
		return swapPaths{}, err
	}
	from, err := windows.UTF16PtrFromString(`\\?\` + filepath.Join(work.Name(), "pending"))
	if err != nil {
		return swapPaths{}, err
	}
	if err := missing(work, capture); err != nil {
		return swapPaths{}, err
	}
	backup, err := windows.UTF16PtrFromString(`\\?\` + filepath.Join(work.Name(), capture))
	if err != nil {
		return swapPaths{}, err
	}
	// 不忽略 ACL 合并错误。ReplaceFileW 不支持写穿标志，暂存文件在此前已执行 Sync。
	if err := replaceFileW.Find(); err != nil {
		return swapPaths{}, err
	}
	return swapPaths{to, from, backup, work, capture}, nil
}

// 只尝试一次。即使返回成功也须复读目标和实际备份，出错不能重放。
func (p swapPaths) captureOld() error {
	ok, _, err := replaceFileW.Call(uintptr(unsafe.Pointer(p.to)), uintptr(unsafe.Pointer(p.from)), uintptr(unsafe.Pointer(p.backup)), 0, 0, 0)
	runtime.KeepAlive(p)
	if ok == 0 {
		return err
	}
	return nil
}

// 系统可能替换已有的备份名。先捕获到每次提交独有的随机位置，再用同卷
// 禁止覆盖的改名发布为 actual。若有人抢占固定名称，两份原样保留。
func (p swapPaths) apply() error {
	if err := p.captureOld(); err != nil {
		return err
	}
	return moveNew(p.work, p.capture, p.work, "actual")
}
