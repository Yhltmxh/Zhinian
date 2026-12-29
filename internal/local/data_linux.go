package local

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// Linux 仅用于开发与回归，测试数据始终使用本机临时卷。
func checkLocation(string) error                     { return nil }
func resolveDir(dir string) (string, error)          { return filepath.EvalSymlinks(dir) }
func makePrivate(parent *os.Root, name string) error { return parent.Mkdir(name, 0700) }
func openDirectory(parent *os.Root, name string) (*os.File, error) {
	return parent.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
}
func privateAccess(_ *os.File, fi os.FileInfo) bool {
	stat, ok := fi.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid()) && fi.Mode().Perm() == 0700
}

func acquire(parent *os.Root) (*os.File, error) {
	// Linux 允许替换已打开的锁文件。直接锁目录，锁文件被删除或改名也不会出现第二个执行者。
	root, err := openDirectory(parent, ".")
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(root.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			err = ErrInUse
		}
		return nil, errors.Join(err, root.Close())
	}
	// 目录 flock 也可能由库或下级数据根持有。仅数据根另加随句柄关闭的只读标记，
	// 启动器查到此标记后才能尝试读取联络信息。
	marker := unix.Flock_t{Type: unix.F_RDLCK, Len: 1}
	if err := unix.FcntlFlock(root.Fd(), unix.F_OFD_SETLK, &marker); err != nil {
		return nil, errors.Join(err, root.Close())
	}
	fd, err := syscall.Openat(int(root.Fd()), leaseName, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, errors.Join(err, root.Close())
	}
	f := os.NewFile(uintptr(fd), leaseName)
	fi, err := f.Stat()
	if err = errors.Join(err, f.Close()); err != nil {
		return nil, errors.Join(err, root.Close())
	}
	stat, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || !fi.Mode().IsRegular() || stat.Nlink != 1 {
		return nil, errors.Join(errUnsafe, root.Close())
	}
	return root, nil
}

// 只查询写锁是否会受到标记阻止，不申请写锁，也不据此授权访问应用。
func activeDataRoot(dir *os.Root) bool {
	f, err := openDirectory(dir, ".")
	if err != nil {
		return false
	}
	marker := unix.Flock_t{Type: unix.F_WRLCK, Len: 1}
	err = unix.FcntlFlock(f.Fd(), unix.F_OFD_GETLK, &marker)
	return errors.Join(err, f.Close()) == nil && marker.Type == unix.F_RDLCK && marker.Pid == -1 && marker.Start == 0 && marker.Len == 1
}
