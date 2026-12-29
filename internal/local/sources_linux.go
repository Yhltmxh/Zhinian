package local

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// 文件标识只用于核对同一卷和目录，不根据用户可编辑的别名生成。
func fileIdentity(f *os.File) (fileKey, error) {
	fi, err := f.Stat()
	if err != nil {
		return fileKey{}, err
	}
	stat, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fileKey{}, errUnsafe
	}
	return fileKey{volume: uint64(stat.Dev), value: fmt.Sprintf("%x", stat.Ino)}, nil
}

// 开发环境直接锁资料库目录，不在库内留下锁文件。
func lockSources(f *os.File, _ string) (func() error, error) {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			err = ErrInUse
		}
		return nil, err
	}
	// 锁依附于调用方持有的原句柄，无额外文件要关闭。
	return nil, nil
}
