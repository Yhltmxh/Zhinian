package local

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

const (
	dataMarker = "Data"
	// 沿用早期版本的资料库互斥名称，两库不能交叉接管。
	libraryMarker = "Sources"
	childMarker   = "Children"
)

func markerName(role, id string) (*uint16, error) {
	return windows.UTF16PtrFromString(`Global\Zhinian-` + role + "-" + id)
}

// 共享对象只靠句柄存续。先公开本次占用，再查看冲突角色。两个角色同时竞争时
// 至少一方能看到对方，不会在先查后建的空隙里同时通过。拒绝时也要关闭新句柄。
func (l *treeLease) mark(role, id string) error {
	name, err := markerName(role, id)
	if err != nil {
		return err
	}
	h, err := windows.CreateMutex(nil, false, name)
	if h != 0 {
		*l = append(*l, func() error { return windows.CloseHandle(h) })
	}
	if err != nil {
		if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) || h == 0 {
			return err
		}
		if role != childMarker {
			return ErrInUse
		}
	}
	for _, conflict := range []string{dataMarker, libraryMarker, childMarker} {
		if role == conflict {
			continue
		}
		other, err := markerName(conflict, id)
		if err != nil {
			return err
		}
		found, err := windows.OpenMutex(windows.SYNCHRONIZE, false, other)
		if err == nil {
			return errors.Join(ErrLibrary, windows.CloseHandle(found))
		}
		if !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return err
		}
	}
	return nil
}

// 以卷号和目录文件索引命名，允许不同进程、会话或应用数据目录中的同级库共用祖先。
func (l *treeLease) share(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	key, err := fileIdentity(f)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return l.mark(childMarker, key.id())
}

func dataIdentity(root *os.Root) (string, error) {
	f, err := root.Open(".")
	if err != nil {
		return "", err
	}
	key, err := fileIdentity(f)
	if err = errors.Join(err, f.Close()); err != nil {
		return "", err
	}
	return key.id(), nil
}

func (l *treeLease) dataRoot(root *os.Root) error {
	id, err := dataIdentity(root)
	if err != nil {
		return err
	}
	return l.mark(dataMarker, id)
}

// 不凭路径中的锁文件或临时端口判断运行状态。核对实际目录的用途后仍须完成握手。
func activeDataRoot(dir *os.Root) bool {
	id, err := dataIdentity(dir)
	if err != nil {
		return false
	}
	name, err := markerName(dataMarker, id)
	if err != nil {
		return false
	}
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, name)
	return err == nil && windows.CloseHandle(h) == nil
}
