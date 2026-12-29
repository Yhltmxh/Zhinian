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

// 全部数据根共用当前用户的受控锁目录，避免把锁或临时内容交给 Obsidian。
func lockSources(f *os.File, id string) (lock *os.File, err error) {
	base, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(base) {
		return nil, errUnsafe
	}
	resolved, err := resolveDir(base)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil || containsDir(fi, resolved) {
		return nil, errUnsafe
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
