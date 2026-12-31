package local

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// 开发环境只在当前私有目录所在卷创建无名文件。未完整同步前强停，目录里不会出现半份正文。
func newResponseFile(dir *os.Root) (*os.File, error) {
	parent, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	fd, err := unix.Openat(int(parent.Fd()), ".", unix.O_CLOEXEC|unix.O_TMPFILE|unix.O_WRONLY, 0600)
	if err != nil {
		return nil, errors.Join(err, parent.Close())
	}
	f := os.NewFile(uintptr(fd), "")
	if err = parent.Close(); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}

// 仅给本次打开的文件添加一个新名字。缺少卷支持时停止，不能改用会遗留半份回答的普通写入。
func keepResponseFile(dir *os.Root, f *os.File, name string) error {
	parent, err := dir.Open(".")
	if err != nil {
		return err
	}
	err = unix.Linkat(int(f.Fd()), "", int(parent.Fd()), name, unix.AT_EMPTY_PATH)
	return errors.Join(err, parent.Close())
}

// 开发卷与私有快照共用同目录相对改名，改名前已复核临时件。
func publishResponseFile(dir *os.Root, _ *os.File, temp, slotName string) error {
	return dir.Rename(temp, slotName)
}
