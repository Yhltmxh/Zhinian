package local

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func excludedFile(os.FileInfo) bool { return false }

// 单个分量经目录句柄打开，不追随链接。即使检查后被换成管道也不会等待写端。
func openListed(dir *os.Root, name string) (*os.File, error) {
	parent, err := openDirectory(dir, ".")
	if err != nil {
		return nil, err
	}
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err = errors.Join(err, parent.Close()); err != nil {
		if fd >= 0 {
			err = errors.Join(err, unix.Close(fd))
		}
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}
