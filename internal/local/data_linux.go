package local

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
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
