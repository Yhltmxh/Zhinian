package local

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 只共享读取。已有写者或删除句柄时必须失败，不能退回普通打开再比较一次摘要。
func openPinnedFile(dir *os.Root, name string) (*os.File, error) {
	longName := `\\?\` + filepath.Join(dir.Name(), name)
	ptr, err := windows.UTF16PtrFromString(longName)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(ptr, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_OPEN_NO_RECALL, 0)
	if err != nil {
		return nil, err
	}
	actual, err := normalizedName(h)
	if err != nil || actual != longName {
		return nil, errors.Join(errUnsafe, err, windows.CloseHandle(h))
	}
	return os.NewFile(uintptr(h), longName), nil
}

// NTFS 的 ChangeTime 还涵盖同文件改名、内容改回原样等情形，不依赖可自行还原的修改时间。
func pinnedChange(f *os.File, _ os.FileInfo) string {
	var info struct {
		created, accessed, written, changed int64
		attributes                          uint32
		padding                             uint32
	}
	if windows.GetFileInformationByHandleEx(windows.Handle(f.Fd()), windows.FileBasicInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))) != nil || info.changed == 0 {
		return ""
	}
	return strconv.FormatInt(info.changed, 10)
}
