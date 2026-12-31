package local

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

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
	lock, err := s.libraryLockFile(s.Identity())
	if lock != nil {
		s.tree = append(s.tree, lock.Close)
	}
	return err
}

// 第一把库锁也必须落在第二个库之外。先核对两个目录，再在锁文件创建前复查。
func lockBase(fi os.FileInfo, path string) (string, error) {
	base, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(base) {
		return "", errUnsafe
	}
	resolved, err := resolveDir(base)
	if err != nil || containsDir(fi, resolved) {
		return "", errUnsafe
	}
	area, err := os.Lstat(filepath.Join(resolved, "ZhinianLibraryLocks"))
	if err == nil {
		if !area.IsDir() || containsDir(area, path) {
			return "", errUnsafe
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return resolved, nil
}

// 全部数据根共用当前用户的受控锁目录，避免把锁或临时内容交给 Obsidian。
func (s *libraryRoot) libraryLockFile(id string) (lock *os.File, err error) {
	f := s.handle
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	resolved, err := lockBase(fi, f.Name())
	if err != nil {
		return nil, err
	}
	// 允许测试或便携运行把应用数据区设为当前数据根，此时锁目录与默认两库并列。
	// 其他位置须另查祖先，防止在尚未挂载的默认库或另一个实例的库内留运行文件。
	if resolved != s.data.root.Name() {
		if err := s.tree.parents(resolved); err != nil {
			return nil, err
		}
		if err := s.tree.share(resolved); err != nil {
			return nil, err
		}
	}
	root, err := os.OpenRoot(resolved)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	area, err := openPrivateName(root, "ZhinianLibraryLocks", true)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, area.Close()) }()
	if err := s.tree.share(area.Name()); err != nil {
		return nil, err
	}
	current, err := area.Stat(".")
	if err != nil || os.SameFile(fi, current) || containsDir(current, f.Name()) {
		return nil, errUnsafe
	}
	dir, err := childDir(area, id, true)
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
