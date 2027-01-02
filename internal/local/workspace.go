package local

import (
	"errors"
	"os"
)

// ErrLibrary 表示指定库、备份目标或词表导出目标未能安全挂载，不得作为同一数据根已有运行实例的唤醒信号。
var ErrLibrary = errors.New("请检查库目录是否已存在、彼此独立且未被其他实例占用")

// 只传递可公开的挂载失败原因。底层路径、ACL 和操作系统错误不进入启动窗口。
type mountIssue string

const (
	badLibrary  mountIssue = "指定目录不存在、无法访问或与其他用途重叠。请检查库和目标目录。"
	busyLibrary mountIssue = "库或目标目录已被其他实例占用。请先关闭占用它的实例。"
)

// Error 只包含固定的中文提示，不附用户目录或系统错误。
func (issue mountIssue) Error() string { return string(issue) }

// Is 保留库挂载失败的原分类，不匹配数据根的 ErrInUse。
func (issue mountIssue) Is(err error) bool { return err == ErrLibrary }

// LibraryFailure 将已确定的挂库错误转换为安全提示。即使内层是 ErrInUse，
// 也不能向启动器保留唤醒数据根的信号，或因关闭错误带出路径。
func LibraryFailure(err error) error {
	if err == nil {
		return nil
	}
	var issue mountIssue
	if errors.As(err, &issue) {
		return issue
	}
	if errors.Is(err, ErrInUse) {
		return busyLibrary
	}
	return badLibrary
}

// OpenWorkspace 先排除数据根在指定库内的情况，再独占数据根并按主库、资料库顺序挂载。
// 仅挂载明确指定的已有目录。缺省库仍按需打开。任何失败都会释放本次已取得的锁。
func OpenWorkspace(data, vault, sources string) (*Data, error) {
	return OpenWorkspaceWithBackup(data, vault, sources, "")
}

// OpenWorkspaceWithBackup 另可选择一个现有的独立备份目标。只固定位置，不创建副本或授予权限。
func OpenWorkspaceWithBackup(data, vault, sources, backup string) (*Data, error) {
	return OpenWorkspaceWithIME(data, vault, sources, backup, "")
}

// OpenWorkspaceWithIME 在启动前固定可选词表目标，不创建目录、推断日用配置或授予写权。
// 先按每级实际目录拒绝重定向，再与其他用途共同查重。历史目标由应用按签收记录另核。
func OpenWorkspaceWithIME(data, vault, sources, backup, export string) (*Data, error) {
	var site IMESite
	if export != "" {
		s, err := imeSite(export)
		if err != nil {
			return nil, badLibrary
		}
		site = s
	}
	if vault != "" || sources != "" || backup != "" || export != "" {
		if err := checkWorkspace(data, vault, sources, backup, export); err != nil {
			return nil, LibraryFailure(err)
		}
	}
	return openCheckedWorkspace(data, vault, sources, backup, export, site)
}

func openCheckedWorkspace(data, vault, sources, backup, export string, site IMESite) (*Data, error) {
	var target *IMETarget
	if export != "" {
		actual, err := resolveDir(export)
		if err != nil {
			return nil, badLibrary
		}
		dir, err := pinLibrary("ime-export", export, actual)
		if errors.Is(err, ErrInUse) && runningWorkspace(data) {
			return nil, ErrInUse
		}
		if err != nil {
			return nil, LibraryFailure(err)
		}
		target = &IMETarget{dir: dir, site: site}
		if target.checkBinding() != nil {
			return nil, errors.Join(ErrLibrary, dir.close())
		}
	}
	d, err := openData(data, target)
	if err != nil {
		if target != nil {
			err = errors.Join(err, target.dir.close())
		}
		return nil, err
	}
	if target != nil {
		d.imeExport = target
		target.dir.data = d
		if err = target.verify(); err == nil {
			err = target.dir.finishLibraryLock()
		}
	}
	if err == nil && vault != "" {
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
	if err == nil && target != nil {
		err = target.verify()
	}
	if err != nil {
		return nil, errors.Join(LibraryFailure(err), d.Close())
	}
	return d, nil
}

// 重复启动可能先遇到同一词表目录。只查已有数据根的活动标记，仍由启动器另做握手。
func runningWorkspace(path string) bool {
	dir, err := absoluteRoot(path)
	if err != nil {
		return false
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	active := activeDataRoot(root)
	return root.Close() == nil && active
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
