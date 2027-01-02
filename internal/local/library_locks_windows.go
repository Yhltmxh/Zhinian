package local

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

const lockAreaName = "ZhinianLibraryLocks"

const (
	lockRedirect mountIssue = "用户缓存存在无法核实的重定向。请检查缓存位置和库锁目录是否为联接。"
	lockAccess   mountIssue = "库锁目录权限不符合要求。请核对所有者和当前用户的独占权限。"
	lockIdentity mountIssue = "无法核实库锁目录的身份。请检查缓存是否位于本机固定 NTFS 卷，目录是否被替换。"
)

func lockFailure(err error) error {
	var issue mountIssue
	switch {
	case err == nil, errors.As(err, &issue), errors.Is(err, ErrInUse):
		return err
	case errors.Is(err, os.ErrPermission):
		return lockAccess
	case errors.Is(err, syscall.ELOOP):
		return lockRedirect
	case errors.Is(err, ErrLibrary):
		return busyLibrary
	default:
		return lockIdentity
	}
}

// cache 是用户缓存根，parent 是实际锁目录的父级。首次创建前尚无目录身份。
type lockArea struct {
	cache  string
	parent string
	info   os.FileInfo
}

// 首把锁也必须在所有预选库之外，预检只查已有位置，不创建锁目录。
func lockBase(fi os.FileInfo, path string) (string, error) {
	area, err := locateLockArea(fi, path)
	return area.parent, lockFailure(err)
}

// 虚拟化进程经 Win32 访问 AppData 的子目录时可能落在应用包缓存内。
// 先按原名打开目录自身，禁止跟随末级联接，再从同一句柄核对实际位置和私有权限。
// 直接从逻辑父级调用 Root.Lstat 会把系统重定向也当成 ELOOP。
func locateLockArea(fi os.FileInfo, path string) (site lockArea, err error) {
	base, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(base) {
		return site, errUnsafe
	}
	cache, err := resolveDir(base)
	if err != nil {
		return site, err
	}
	if containsDir(fi, cache) {
		return site, badLibrary
	}
	site.cache, site.parent = cache, cache
	before, err := os.Lstat(filepath.Join(cache, lockAreaName))
	if errors.Is(err, os.ErrNotExist) {
		// 首次创建前还没有句柄指明应用包。预选库不能是潜在重定向位置的祖先。
		if packageCacheAncestor(cache, path) {
			if system, err := systemCache(cache); err != nil || system {
				return site, lockRedirect
			}
		}
		return site, nil
	}
	if err != nil {
		return site, err
	}
	if directoryRedirected(before) {
		return site, lockRedirect
	}
	if !before.IsDir() {
		return site, lockIdentity
	}
	root, err := os.OpenRoot(cache)
	if err != nil {
		return site, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	f, err := openDirectory(root, lockAreaName)
	if err != nil {
		return site, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	info, err := f.Stat()
	if err != nil || !info.IsDir() || !os.SameFile(before, info) {
		return site, lockIdentity
	}
	if !privateAccess(f, info) {
		return site, lockAccess
	}
	actual, err := directoryPath(f)
	if err != nil || filepath.Base(actual) != lockAreaName {
		return site, errUnsafe
	}
	parent := filepath.Dir(actual)
	if parent != cache {
		// 只承认系统用户缓存内按原名打开的同一目录。自选缓存不能借同名层次改指。
		if system, err := systemCache(cache); err != nil || !system || !packageCacheParent(cache, parent) {
			return site, lockRedirect
		}
	}
	if containsDir(fi, parent) || containsDir(info, path) {
		return site, badLibrary
	}
	site.parent, site.info = parent, info
	return site, nil
}

func systemCache(cache string) (bool, error) {
	known, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, windows.KF_FLAG_DONT_VERIFY|windows.KF_FLAG_NO_PACKAGE_REDIRECTION)
	return strings.EqualFold(known, cache), err
}

// 锁目录未知时只排除 Packages、包目录、LocalCache 及其 Local 自身，其他子树仍可使用。
func packageCacheAncestor(cache, path string) bool {
	rel, err := filepath.Rel(cache, path)
	if err != nil {
		return false
	}
	parts := strings.Split(rel, string(filepath.Separator))
	return len(parts) <= 4 && strings.EqualFold(parts[0], "Packages") &&
		(len(parts) < 3 || strings.EqualFold(parts[2], "LocalCache")) &&
		(len(parts) < 4 || strings.EqualFold(parts[3], "Local"))
}

func packageCacheParent(cache, parent string) bool {
	if !packageCacheAncestor(cache, parent) {
		return false
	}
	for range 4 {
		if parent == cache {
			return false
		}
		fi, err := os.Lstat(parent)
		if err != nil || !fi.IsDir() || directoryRedirected(fi) {
			return false
		}
		parent = filepath.Dir(parent)
	}
	return parent == cache
}

// 用实际祖先声明占用。只有缓存根就是本数据根时，才能复用本实例已取得的排他标记。
func (s *libraryRoot) reserveCache(parent string) error {
	if parent == s.data.root.Name() {
		return nil
	}
	if err := s.tree.parents(parent); err != nil {
		return err
	}
	return s.tree.share(parent)
}

func (s *libraryRoot) prepareLockArea(fi os.FileInfo) (site lockArea, err error) {
	site, err = locateLockArea(fi, s.path)
	if err != nil {
		return site, err
	}
	if err = s.reserveCache(site.parent); err != nil || site.info != nil {
		return site, err
	}
	root, err := os.OpenRoot(site.cache)
	if err != nil {
		return site, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	if err = makePrivate(root, lockAreaName); err != nil && !errors.Is(err, os.ErrExist) {
		return site, err
	}
	// 创建可能首次触发虚拟化。复查实际目录后才允许创建单库子目录。
	created, err := locateLockArea(fi, s.path)
	if err != nil || created.cache != site.cache || created.info == nil {
		return site, errors.Join(errUnsafe, err)
	}
	if created.parent != site.parent {
		err = s.reserveCache(created.parent)
	}
	return created, err
}
