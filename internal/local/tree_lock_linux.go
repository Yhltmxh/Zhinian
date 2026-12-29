package local

import (
	"errors"
	"os"
	"syscall"
)

// 共享锁与数据根、库根已有的排他 flock 使用同一个目录身份，不在祖先目录写文件。
func (l *treeLease) share(path string) error {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	*l = append(*l, f.Close)
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrLibrary
	}
	return err
}

// acquire 已在目录本身持排他锁，不需要命名对象。
func (l *treeLease) dataRoot(*os.Root) error { return nil }
