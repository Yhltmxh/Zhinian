package local

import (
	"errors"
	"os"
)

// ErrLibrary 只表示指定库未能安全挂载，不得作为同一数据根已有运行实例的唤醒信号。
var ErrLibrary = errors.New("请检查库目录是否已存在、彼此独立且未被其他实例占用")

// OpenWorkspace 先排除数据根在指定库内的情况，再独占数据根并按主库、资料库顺序挂载。
// 仅挂载明确指定的已有目录。缺省库仍按需打开。任何失败都会释放本次已取得的锁。
func OpenWorkspace(data, vault, sources string) (*Data, error) {
	if vault != "" || sources != "" {
		if err := checkWorkspace(data, vault, sources); err != nil {
			return nil, ErrLibrary
		}
	}
	d, err := OpenData(data)
	if err != nil {
		return nil, err
	}
	if vault != "" {
		_, err = d.OpenVault(vault)
	}
	if err == nil && sources != "" {
		_, err = d.OpenSources(sources, false)
	}
	if err != nil {
		return nil, errors.Join(ErrLibrary, d.Close())
	}
	return d, nil
}

// 启动可能补建多级目录。最近现存祖先也须在两个库外，不能先在库内留下运行文件再退出。
func checkWorkspace(data, vault, sources string) error {
	p, err := absoluteRoot(data)
	if err != nil {
		return err
	}
	ancestor, missing, err := existingParent(p)
	if err != nil {
		return err
	}
	base, err := os.Stat(ancestor)
	if err != nil {
		return err
	}
	var first os.FileInfo
	var firstPath string
	for _, path := range []string{vault, sources} {
		if path == "" {
			continue
		}
		abs, err := absoluteRoot(path)
		if err != nil {
			return err
		}
		dir, err := resolveDir(abs)
		if err != nil {
			return err
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() || containsDir(info, ancestor) || len(missing) == 0 && containsDir(base, dir) {
			return errUnsafe
		}
		if first != nil && (containsDir(first, dir) || containsDir(info, firstPath)) {
			return errUnsafe
		}
		if _, err := lockBase(info, dir); err != nil {
			return err
		}
		first, firstPath = info, dir
	}
	return nil
}
