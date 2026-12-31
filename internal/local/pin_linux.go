package local

import (
	"errors"
	"os"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

// 仅用于隔离开发目录。协作写者的排他锁会阻止交接，非协作编辑器不受 flock 约束。
func openPinnedFile(dir *os.Root, name string) (*os.File, error) {
	f, err := openListed(dir, name)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_SH|unix.LOCK_NB); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}

func pinnedChange(_ *os.File, now os.FileInfo) string {
	stat, ok := now.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return strconv.FormatInt(stat.Ctim.Nano(), 10)
}
