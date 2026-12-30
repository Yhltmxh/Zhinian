package local

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// 两个目录句柄均须保持打开。禁用覆盖和跨卷复制，最后一刻出现的目标仍由系统拒绝替换。
func moveNew(stage *os.Root, tmp string, target *os.Root, name string) error {
	from, err := windows.UTF16PtrFromString(filepath.Join(stage.Name(), tmp))
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(filepath.Join(target.Name(), name))
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH)
}
