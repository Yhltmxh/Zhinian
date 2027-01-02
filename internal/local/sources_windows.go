package local

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// 本地固定 NTFS 卷上使用卷序列号和文件索引。改名、盘符或目录联接不会改变该组合。
func fileIdentity(f *os.File) (fileKey, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info); err != nil {
		return fileKey{}, err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fileKey{}, errUnsafe
	}
	return fileKey{volume: uint64(info.VolumeSerialNumber), value: fmt.Sprintf("%08x%08x", info.FileIndexHigh, info.FileIndexLow)}, nil
}

// 进程可以使用不同的应用数据目录。先按目录身份互斥，再在用户区取得锁文件。
func (s *libraryRoot) claimLibrary() error {
	return s.tree.mark(libraryMarker, s.Identity())
}

func (s *libraryRoot) finishLibraryLock() error {
	fi, err := s.handle.Stat()
	if err != nil {
		return err
	}
	site, err := s.prepareLockArea(fi)
	if err != nil {
		return lockFailure(err)
	}
	lock, err := s.libraryLockFile(site, fi)
	if lock != nil {
		s.tree = append(s.tree, lock.Close)
	}
	return lockFailure(err)
}

// 全部数据根共用当前用户的受控锁目录，避免把锁或临时内容交给 Obsidian。
func (s *libraryRoot) libraryLockFile(site lockArea, fi os.FileInfo) (lock *os.File, err error) {
	root, err := os.OpenRoot(site.parent)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	area, err := openPrivateName(root, lockAreaName, false)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, area.Close()) }()
	// 祖先声明与相对打开之间可能换入另一份同样私有的目录，必须仍是原句柄的身份。
	current, err := area.Stat(".")
	if err != nil || !os.SameFile(site.info, current) || os.SameFile(fi, current) || containsDir(current, s.path) {
		return nil, errUnsafe
	}
	if err := s.tree.share(area.Name()); err != nil {
		return nil, err
	}
	dir, err := childDir(area, s.Identity(), true)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	// 最后一级也可能已被其他启动器指定为数据目录，不能仅凭其上层属于应用区就写锁。
	if err := s.tree.share(dir.Name()); err != nil {
		return nil, err
	}
	return acquire(dir)
}
