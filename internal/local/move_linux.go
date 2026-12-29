package local

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// 按两个受控目录句柄同卷排他改名。内核或卷不支持时拒绝，不能退回可能覆盖的 Rename。
func moveNew(stage *os.Root, tmp string, target *os.Root, name string) (err error) {
	from, err := stage.Open(".")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, from.Close()) }()
	to, err := target.Open(".")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, to.Close()) }()
	return unix.Renameat2(int(from.Fd()), tmp, int(to.Fd()), name, unix.RENAME_NOREPLACE)
}
