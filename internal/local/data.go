// Package local 管理实例互斥和受数据根约束的本机文件，不决定业务读写权限。
package local

import (
	"errors"
	"os"
	"path/filepath"
)

// ErrInUse 表示已有进程持有同一目录，只能请求原进程打开页面。
var ErrInUse = errors.New("数据目录正在使用")

var errUnsafe = errors.New("目录、文件身份或私有区权限不可靠")

const leaseName = ".zhinian.lock"

// Data 持有一个数据目录。目录句柄约束私有文件访问，执行者退出前不得释放。
type Data struct {
	private *os.Root
	lock    *os.File
}

// OpenData 取得本地数据目录的独占使用权。允许指定根目录的别名，拒绝重定向私有区。
func OpenData(path string) (*Data, error) {
	dir, err := dataPath(path)
	if err != nil {
		return nil, err
	}
	lock, err := acquire(dir)
	if err != nil {
		return nil, err
	}
	private, err := openPrivate(dir, true)
	if err != nil {
		return nil, errors.Join(err, lock.Close())
	}
	return &Data{private: private, lock: lock}, nil
}

func dataPath(path string) (string, error) {
	if path == "" {
		return "", errUnsafe
	}
	dir, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if err := checkVolume(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	return dir, checkVolume(dir)
}

func openPrivate(dir string, create bool) (*os.Root, error) {
	path := filepath.Join(dir, "private")
	if create {
		if err := makePrivate(path); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() || !privateAccess(path, fi) {
		return nil, errUnsafe
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	current, err := root.Stat(".")
	if err != nil || !os.SameFile(fi, current) {
		return nil, errors.Join(errUnsafe, err, root.Close())
	}
	return root, nil
}

// Close 关闭私有目录，最后释放目录锁。锁文件保留，防止竞争者各锁不同文件。
func (d *Data) Close() error { return errors.Join(d.private.Close(), d.lock.Close()) }
