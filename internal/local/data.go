// Package local 管理实例互斥和受数据根约束的本机文件，不决定业务读写权限。
package local

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// ErrInUse 表示已有进程持有同一目录。仅数据根冲突可以请求原实例打开工作台。
var ErrInUse = errors.New("数据目录正在使用")

var errUnsafe = errors.New("目录、文件身份或私有区权限不可靠")

const leaseName = ".zhinian.lock"

// Data 持有一个数据目录。目录句柄约束私有文件访问，执行者退出前不得释放。
type Data struct {
	mu     sync.RWMutex
	commit sync.Mutex
	// observe 仅供测试进程确认真实快照已发布，不传递名称或正文。由 mu 保护。
	observe func(string, uint64)
	// keys 只由持有 commit 的执行者使用。关闭实例或切换凭据后丢弃。
	keys      map[string]*memoryKey
	selected  string
	libraryMu sync.Mutex
	vault     *Vault
	sources   *Sources
	backup    *BackupTarget
	imeExport *IMETarget
	root      *os.Root
	private   *os.Root
	lock      *os.File
	tree      treeLease
}

// CommitLock 提供当前数据根的短提交锁，按同一顺序串行化授权变更和最后一步操作。
// 先取此锁再读写快照。不可重入，也不能持锁等待外部服务或用户。
func (d *Data) CommitLock() *sync.Mutex { return &d.commit }

// OpenData 独占本地数据目录，必要时创建目录。接受根目录别名，拒绝重定向私有区或含 .. 的路径。
// 成功后由调用方 Close。失败可能保留空目录和锁文件，不能据文件存在推断实例存活。
func OpenData(path string) (*Data, error) { return openData(path, nil) }

func openData(path string, target *IMETarget) (result *Data, err error) {
	var lease treeLease
	defer func() {
		if result == nil {
			err = errors.Join(err, lease.close())
		}
	}()
	selected, err := absoluteRoot(path)
	if err != nil {
		return nil, err
	}
	dir, err := guardedDataPath(selected, &lease, target)
	if err != nil {
		return nil, err
	}
	// 从这里开始只用已打开的根。旧路径可能在锁定后被移动，不能再据它找私有区。
	parent, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	if err := lease.dataRoot(parent); err != nil {
		return nil, errors.Join(err, parent.Close())
	}
	if target != nil && target.checkDataPath(dir, false) != nil {
		return nil, errors.Join(ErrLibrary, parent.Close())
	}
	lock, err := acquire(parent)
	if err != nil {
		return nil, errors.Join(err, parent.Close())
	}
	private, err := openPrivate(parent, true)
	if err != nil {
		return nil, errors.Join(err, parent.Close(), lock.Close())
	}
	d := &Data{root: parent, private: private, lock: lock, selected: selected}
	if err := d.verifyBoundary(); err != nil {
		return nil, errors.Join(err, d.Close())
	}
	d.tree = lease
	return d, nil
}

func absoluteRoot(path string) (string, error) {
	if path == "" || (filepath.VolumeName(path) != "" && !filepath.IsAbs(path)) {
		return "", errUnsafe
	}
	// 先清理 .. 会改变别名后的实际父目录。拒绝歧义输入，不能在另一个同名目录落盘。
	for _, part := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return "", errUnsafe
		}
	}
	dir, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if err := checkLocation(dir); err != nil {
		return "", err
	}
	return dir, nil
}

// dir 已通过 absoluteRoot 的平台路径检查。
func existingParent(dir string) (string, []string, error) {
	var err error
	// 先核最近的现存目录，防止经联接在不支持的卷上创建子目录。
	var missing []string
	for {
		_, err = os.Lstat(dir)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrNotExist) || filepath.Dir(dir) == dir {
			return "", nil, err
		}
		missing = append(missing, filepath.Base(dir))
		dir = filepath.Dir(dir)
	}
	dir, err = resolveDir(dir)
	return dir, missing, err
}

func dataPath(dir string, lease *treeLease) (string, error) { return guardedDataPath(dir, lease, nil) }

func guardedDataPath(dir string, lease *treeLease, target *IMETarget) (string, error) {
	dir, missing, err := existingParent(dir)
	if err != nil {
		return "", err
	}
	if target != nil && target.checkDataPath(dir, len(missing) > 0) != nil {
		return "", ErrLibrary
	}
	if err := lease.parents(dir); err != nil {
		return "", err
	}
	for i := len(missing) - 1; i >= 0; i-- {
		// 在现存祖先上声明占用后才补下一级。创建失败也不能留下库内锁或私有状态。
		if target != nil && target.checkDataPath(dir, true) != nil {
			return "", ErrLibrary
		}
		if err := lease.share(dir); err != nil {
			return "", err
		}
		dir = filepath.Join(dir, missing[i])
		if err = os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
		actual, err := resolveDir(dir)
		if err != nil || actual != dir {
			return "", errors.Join(errUnsafe, err)
		}
	}
	return dir, nil
}

func openPrivate(parent *os.Root, create bool) (*os.Root, error) {
	return openPrivateName(parent, "private", create)
}

func openPrivateName(parent *os.Root, name string, create bool) (*os.Root, error) {
	if create {
		if err := makePrivate(parent, name); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	// 用同一打开句柄核所有者、权限和目录身份，避免延迟取文件 ID 时同名目录已被替换。
	before, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.IsDir() {
		return nil, errUnsafe
	}
	f, err := openDirectory(parent, name)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil || !fi.IsDir() || !os.SameFile(before, fi) || !privateAccess(f, fi) {
		return nil, errors.Join(errUnsafe, err, f.Close())
	}
	root, err := parent.OpenRoot(name)
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	current, err := root.Stat(".")
	err = errors.Join(err, f.Close())
	if err != nil || !os.SameFile(fi, current) {
		return nil, errors.Join(errUnsafe, err, root.Close())
	}
	return root, nil
}

// Close 关闭私有目录，最后释放目录锁。锁文件保留，防止竞争者各锁不同文件。
func (d *Data) Close() error {
	clear(d.keys)
	var err error
	if d.sources != nil {
		err = d.sources.close()
	}
	if d.vault != nil {
		err = errors.Join(err, d.vault.dir.close())
	}
	if d.imeExport != nil {
		err = errors.Join(err, d.imeExport.dir.close())
	}
	if d.backup != nil {
		err = errors.Join(err, d.backup.dir.close())
	}
	return errors.Join(err, d.private.Close(), d.root.Close(), d.lock.Close(), d.tree.close())
}
