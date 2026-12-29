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

// replaceFile 只执行一次已有文件替换。调用方持有目标沿途目录及本次独占的同卷私有现场，
// 已核对授权、目标和暂存版本。即使返回成功也须另行复读目标和实际备份，出错不能重放。
func replaceFile(target *os.Root, name string, work *os.Root) error {
	if !visibleName(name) || !strings.EqualFold(filepath.Ext(name), ".md") || filepath.Base(name) != name {
		return errUnsafe
	}
	if err := checkParent(work); err != nil {
		return err
	}
	if err := missing(work, "actual"); err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(`\\?\` + filepath.Join(target.Name(), name))
	if err != nil {
		return err
	}
	from, err := windows.UTF16PtrFromString(`\\?\` + filepath.Join(work.Name(), "pending"))
	if err != nil {
		return err
	}
	backup, err := windows.UTF16PtrFromString(`\\?\` + filepath.Join(work.Name(), "actual"))
	if err != nil {
		return err
	}
	// 不忽略 ACL 合并错误。ReplaceFileW 不支持写穿标志，暂存文件在此前已执行 Sync。
	if err := replaceFileW.Find(); err != nil {
		return err
	}
	ok, _, err := replaceFileW.Call(uintptr(unsafe.Pointer(to)), uintptr(unsafe.Pointer(from)), uintptr(unsafe.Pointer(backup)), 0, 0, 0)
	runtime.KeepAlive(to)
	runtime.KeepAlive(from)
	runtime.KeepAlive(backup)
	if ok == 0 {
		return err
	}
	return nil
}
