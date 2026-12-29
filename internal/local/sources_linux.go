package local

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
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
	// ext4 可在删除重建后立即复用 inode。需要文件系统提供含代次的稳定句柄，
	// 不把仅有设备号和 inode 的结果用于跨进程续办。
	handle, _, err := unix.NameToHandleAt(int(f.Fd()), "", unix.AT_EMPTY_PATH)
	if err != nil || handle.Size() == 0 {
		return fileKey{}, errors.Join(errUnsafe, err)
	}
	return fileKey{volume: uint64(stat.Dev), value: fmt.Sprintf("%x:%x:%x", stat.Ino, handle.Type(), handle.Bytes())}, nil
}

// 开发环境直接锁库目录，不在库内留下锁文件。
func lockLibrary(f *os.File, _ string) (func() error, error) {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			err = ErrInUse
		}
		return nil, err
	}
	// 锁依附于调用方持有的原句柄，无额外文件要关闭。
	return nil, nil
}

// Linux 只锁打开的库目录，无需额外的锁文件位置。
func lockBase(os.FileInfo, string) (string, error) { return "", nil }
