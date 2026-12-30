package local

import (
	"errors"
	"os"
)

// ErrLibrary 表示指定库或备份目标未能安全挂载，不得作为同一数据根已有运行实例的唤醒信号。
var ErrLibrary = errors.New("请检查库目录是否已存在、彼此独立且未被其他实例占用")

// OpenWorkspace 先排除数据根在指定库内的情况，再独占数据根并按主库、资料库顺序挂载。
// 仅挂载明确指定的已有目录。缺省库仍按需打开。任何失败都会释放本次已取得的锁。
func OpenWorkspace(data, vault, sources string) (*Data, error) {
	return OpenWorkspaceWithBackup(data, vault, sources, "")
}

// OpenWorkspaceWithBackup 另可选择一个现有的独立备份目标。只固定位置，不创建副本或授予权限。
func OpenWorkspaceWithBackup(data, vault, sources, backup string) (*Data, error) {
	if vault != "" || sources != "" || backup != "" {
		if err := checkWorkspace(data, vault, sources, backup); err != nil {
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
	if err == nil && backup != "" {
		var root *libraryRoot
		root, err = d.openLibrary("backup", backup, false)
		if err == nil {
			d.backup = &BackupTarget{dir: root}
		}
	}
	if err != nil {
		return nil, errors.Join(ErrLibrary, d.Close())
	}
	return d, nil
}

// 启动可能补建多级目录。最近现存祖先也须在所有已选目录外，不能先在其中留下运行文件再退出。
func checkWorkspace(data string, selected ...string) error {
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
	chosen := make(map[string]os.FileInfo)
	for _, path := range selected {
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
		for other, prior := range chosen {
			if containsDir(prior, dir) || containsDir(info, other) {
				return errUnsafe
			}
		}
		if _, err := lockBase(info, dir); err != nil {
			return err
		}
		chosen[dir] = info
	}
	return nil
}
