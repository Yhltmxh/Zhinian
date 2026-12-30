package local

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 从创建开始禁止共享写入和删除，避免在复制中让后续字节跟随文件移到获准目录之外。
func createBackup(dir *os.Root, name string) (*os.File, error) {
	full := `\\?\` + filepath.Join(dir.Name(), name)
	path, err := windows.UTF16PtrFromString(full)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(path, windows.GENERIC_WRITE|windows.READ_CONTROL, windows.FILE_SHARE_READ, nil, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), full), nil
}

// 发布和清理都由已核对内容的同一句柄执行，复查成品时不申请删除权。
func guardBackup(dir *os.Root, name string, p BackupStamp, change bool) (*os.File, error) {
	var access uint32
	if change {
		access = windows.DELETE
	}
	return lockVersion(dir, name, p.Size, Baseline{Identity: p.File, Digest: p.Digest}, access, windows.FILE_SHARE_READ)
}

// 采用 FILE_RENAME_INFORMATION 的同目录单名形式。替换标志和目标目录句柄保持为零。
// Windows 按字节计名长，按本机指针宽度对齐句柄。只传校验过的 B 摘要和固定后缀。
func publishBackup(_ *os.Root, p BackupStamp, file *os.File) error {
	var info struct {
		replace byte
		root    windows.Handle
		length  uint32
		name    [70]uint16
	}
	name, err := windows.UTF16FromString(p.final())
	if err != nil || len(name) != len(info.name) {
		return errors.Join(errUnsafe, err)
	}
	copy(info.name[:], name)
	info.length = uint32((len(name) - 1) * 2)
	var status windows.IO_STATUS_BLOCK
	err = windows.NtSetInformationFile(windows.Handle(file.Fd()), &status, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), windows.FileRenameInformation)
	runtime.KeepAlive(file)
	return err
}

// 句柄已独占删除权，清理时不再通过名字定位文件。
func removeVerified(_ *os.Root, _ string, file *os.File) error {
	remove := byte(1)
	err := windows.SetFileInformationByHandle(windows.Handle(file.Fd()), windows.FileDispositionInfo, &remove, 1)
	return errors.Join(err, file.Close())
}
