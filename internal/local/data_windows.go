package local

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 只在本机固定 NTFS 卷上启用持久状态，映射网络盘和 UNC 也不能当本地盘。
func checkLocation(dir string) error {
	volume := filepath.VolumeName(dir)
	if len(volume) != 2 || volume[1] != ':' || strings.Contains(dir[len(volume):], ":") {
		return errUnsafe
	}
	name, err := windows.UTF16PtrFromString(volume + "\\")
	if err != nil {
		return err
	}
	if windows.GetDriveType(name) != windows.DRIVE_FIXED {
		return errUnsafe
	}
	return nil
}

// 跟随用户指定的数据根别名，以实际句柄所在卷和规范路径为准。
func resolveDir(path string) (dir string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	return directoryPath(f)
}

// 目录身份、权限和最终位置须能在同一打开句柄上核实。
func directoryPath(f *os.File) (string, error) {
	h := windows.Handle(f.Fd())
	var fs [32]uint16
	if err := windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, nil, &fs[0], uint32(len(fs))); err != nil {
		return "", err
	}
	final, err := normalizedName(h)
	if err != nil {
		return "", err
	}
	return fixedNTFS(final, windows.UTF16ToString(fs[:]))
}

// 以打开后的句柄查询保存的大小写。按访问时传入的路径无法辨认只改大小写的重命名。
func normalizedName(h windows.Handle) (string, error) {
	// 常见路径只需小缓冲。调用方会逐一核对清单中的文件，不能每次都分配 64 KiB。
	final := make([]uint16, 512)
	n, err := windows.GetFinalPathNameByHandle(h, &final[0], uint32(len(final)), 0)
	if err == nil && n >= uint32(len(final)) && n <= 32768 {
		final = make([]uint16, n)
		n, err = windows.GetFinalPathNameByHandle(h, &final[0], uint32(len(final)), 0)
	}
	if err != nil || n == 0 || n >= uint32(len(final)) {
		return "", errors.Join(errUnsafe, err)
	}
	return windows.UTF16ToString(final[:n]), nil
}

func fixedNTFS(final, fs string) (string, error) {
	dir, ok := strings.CutPrefix(final, `\\?\`)
	if !ok || fs != "NTFS" || !filepath.IsAbs(dir) || checkLocation(dir) != nil {
		return "", errUnsafe
	}
	return dir, nil
}

func openDirectory(parent *os.Root, child string) (*os.File, error) {
	// Windows 的父目录句柄不共享删除，持有期间限制目录改名。
	path := filepath.Join(parent.Name(), child)
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	// 仅查询属性的句柄不能阻止改名。申请列目录权限并禁止共享删除，直至比完实际目录身份。
	h, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	err = windows.GetFileInformationByHandle(h, &info)
	if err != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return nil, errors.Join(errUnsafe, err, windows.CloseHandle(h))
	}
	return os.NewFile(uintptr(h), path), nil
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

func makePrivate(parent *os.Root, child string) error {
	path := filepath.Join(parent.Name(), child)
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

func privateAccess(f *os.File, _ os.FileInfo) bool {
	expected, err := privateACL()
	if err != nil {
		return false
	}
	sd, err := windows.GetSecurityInfo(windows.Handle(f.Fd()), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	return sd.String() != "" && sd.String() == expected.String()
}

func acquire(parent *os.Root) (*os.File, error) {
	path := filepath.Join(parent.Name(), leaseName)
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
