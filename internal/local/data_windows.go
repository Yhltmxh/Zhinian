package local

import (
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 只在本机固定 NTFS 卷上启用持久状态，映射网络盘和 UNC 也不能当本地盘。
func checkVolume(dir string) error {
	volume := filepath.VolumeName(dir)
	if len(volume) != 2 || volume[1] != ':' {
		return errUnsafe
	}
	name, err := windows.UTF16PtrFromString(volume + "\\")
	if err != nil {
		return err
	}
	if windows.GetDriveType(name) != windows.DRIVE_FIXED {
		return errUnsafe
	}
	var fs [32]uint16
	if err := windows.GetVolumeInformation(name, nil, 0, nil, nil, nil, &fs[0], uint32(len(fs))); err != nil {
		return err
	}
	if windows.UTF16ToString(fs[:]) != "NTFS" {
		return errUnsafe
	}
	return nil
}

// 创建时就隔离继承权限。只能使用当前用户独占的私有区，不能改写已有目录的 ACL。
func privateACL() (*windows.SECURITY_DESCRIPTOR, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	sid := user.User.Sid.String()
	if sid == "" {
		return nil, errUnsafe
	}
	return windows.SecurityDescriptorFromString("O:" + sid + "D:P(A;OICI;FA;;;" + sid + ")")
}

func makePrivate(path string) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	sd, err := privateACL()
	if err != nil {
		return err
	}
	attr := windows.SecurityAttributes{SecurityDescriptor: sd}
	attr.Length = uint32(unsafe.Sizeof(attr))
	return windows.CreateDirectory(name, &attr)
}

func privateAccess(path string, fi os.FileInfo) bool {
	expected, err := privateACL()
	if err != nil {
		return false
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	return sd.String() != "" && sd.String() == expected.String()
}

func acquire(dir string) (*os.File, error) {
	path := filepath.Join(dir, leaseName)
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	// 共享掩码为零，让内核在进程异常退出时也能释放锁。打开重解析点自身，随后拒绝它。
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return nil, ErrInUse
	}
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	err = windows.GetFileInformationByHandle(h, &info)
	if err != nil || info.NumberOfLinks != 1 || info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		return nil, errors.Join(errUnsafe, err, windows.CloseHandle(h))
	}
	return os.NewFile(uintptr(h), path), nil
}
