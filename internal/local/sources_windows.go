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

// 进程可以使用不同的应用数据目录。先利用全局命名对象的存续期互斥，再取得文件锁。
// 不按线程获取所有权，避免 goroutine 换线程后无法释放。已有对象也会返回须关闭的句柄。
func lockLibrary(f *os.File, id string) (func() error, error) {
	// 两库沿用原资料库的互斥名称，与仍在运行的早期版本也须互斥。
	name, err := windows.UTF16PtrFromString(`Global\Zhinian-Sources-` + id)
	if err != nil {
		return nil, err
	}
	marker, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			err = ErrInUse
		}
		if marker != 0 {
			err = errors.Join(err, windows.CloseHandle(marker))
		}
		return nil, err
	}
	lock, err := libraryLockFile(f, id)
	if err != nil {
		if lock != nil {
			err = errors.Join(err, lock.Close())
		}
		return nil, errors.Join(err, windows.CloseHandle(marker))
	}
	return func() error { return errors.Join(lock.Close(), windows.CloseHandle(marker)) }, nil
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
func libraryLockFile(f *os.File, id string) (lock *os.File, err error) {
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	resolved, err := lockBase(fi, f.Name())
	if err != nil {
		return nil, err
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
	current, err := area.Stat(".")
	if err != nil || os.SameFile(fi, current) || containsDir(current, f.Name()) {
		return nil, errUnsafe
	}
	dir, err := childDir(area, id, true)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	return acquire(dir)
}
