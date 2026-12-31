package local

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 创建时即请求关闭删除且不共享写入或删除，进程中断也会由 NTFS 收回未完成的文件。
func newResponseFile(dir *os.Root) (*os.File, error) {
	path := `\\?\` + filepath.Join(dir.Name(), ".writing-"+rand.Text())
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_WRITE|windows.DELETE|windows.READ_CONTROL, windows.FILE_SHARE_READ, nil, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_DELETE_ON_CLOSE, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), path)
	fi, err := f.Stat()
	actual, nameErr := normalizedName(h)
	if err != nil || nameErr != nil || actual != path || !singleFile(f, fi) {
		return nil, errors.Join(errUnsafe, err, nameErr, f.Close())
	}
	return f, nil
}

// 同一句柄在本目录排他改名，挂上完整身份与摘要后才清除关闭删除标志。
// 文件系统不支持任一步骤均保留自动清理，不退回先写正文再登记的流程。
func keepResponseFile(_ *os.Root, f *os.File, name string) error {
	defer runtime.KeepAlive(f)
	h := windows.Handle(f.Fd())
	if err := renameResponseFile(h, name, false); err != nil {
		return err
	}
	flags := uint32(windows.FILE_DISPOSITION_ON_CLOSE)
	return windows.SetFileInformationByHandle(h, windows.FileDispositionInfoEx, (*byte)(unsafe.Pointer(&flags)), uint32(unsafe.Sizeof(flags)))
}

// 只替换私有尝试中轮到的旧槽位，改名时仍独占已核准文件的写入和删除权。
func publishResponseFile(_ *os.Root, f *os.File, _ string, slotName string) error {
	defer runtime.KeepAlive(f)
	return renameResponseFile(windows.Handle(f.Fd()), slotName, true)
}

// FILE_RENAME_INFORMATION 采用同目录单名形式。目标目录句柄为零，长度按字节计。
func renameResponseFile(h windows.Handle, name string, replace bool) error {
	var info struct {
		replace byte
		root    windows.Handle
		length  uint32
		name    [160]uint16
	}
	target, err := windows.UTF16FromString(name)
	if err != nil || len(target) > len(info.name) {
		return errUnsafe
	}
	copy(info.name[:], target)
	info.length = uint32((len(target) - 1) * 2)
	if replace {
		info.replace = 1
	}
	var status windows.IO_STATUS_BLOCK
	return windows.NtSetInformationFile(h, &status, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), windows.FileRenameInformation)
}
