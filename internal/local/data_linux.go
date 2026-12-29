package local

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// Linux 仅用于开发与回归，测试数据始终使用本机临时卷。
func checkVolume(string) error      { return nil }
func makePrivate(path string) error { return os.Mkdir(path, 0700) }
func privateAccess(_ string, fi os.FileInfo) bool {
	stat, ok := fi.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid()) && fi.Mode().Perm()&0077 == 0
}

func acquire(dir string) (*os.File, error) {
	path := filepath.Join(dir, leaseName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			err = ErrInUse
		}
		return nil, errors.Join(err, f.Close())
	}
	fi, err := f.Stat()
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	stat, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || !fi.Mode().IsRegular() || stat.Nlink != 1 {
		return nil, errors.Join(errUnsafe, f.Close())
	}
	return f, nil
}
