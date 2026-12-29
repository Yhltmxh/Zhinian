package local

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type fileKey struct {
	volume uint64
	value  string
}

func (k fileKey) id() string { return digest([]byte(fmt.Sprintf("%x:%s", k.volume, k.value))) }

// Sources 固定当前实例的资料库，目录句柄和锁随 Data 关闭。只能由 archive 在授权范围内写入。
type Sources struct {
	data     *Data
	root     *os.Root
	handle   *os.File
	unlock   func() error
	key      fileKey
	path     string
	selected string
}

// Identity 返回实际目录的身份摘要，不含本机路径。任务冻结后改换库不能沿用旧写入决定。
func (s *Sources) Identity() string { return s.key.id() }

// 按每一级实际目录身份检查重叠。祖先无法核实时按可能重叠处理。
func containsDir(parent os.FileInfo, child string) bool {
	for {
		entry, err := os.Stat(child)
		if err != nil || os.SameFile(parent, entry) {
			return true
		}
		up := filepath.Dir(child)
		if up == child {
			return false
		}
		child = up
	}
}

// OpenSources 按需打开数据根直接下的 sources。仅 create 为真才可创建，读取或恢复不得主动补目录。
// 启动时可显式选择已存在的独立目录，允许其根本身为别名。成功后只接受原目录。
// 即使只读打开，Windows 仍在库外持锁。ErrInUse 时停用此库，不能跨数据根唤醒其他进程。
func (d *Data) OpenSources(path string, create bool) (*Sources, error) {
	d.sourceMu.Lock()
	defer d.sourceMu.Unlock()
	if d.sources != nil {
		if path != "" {
			actual, err := absoluteRoot(path)
			if err != nil {
				return nil, err
			}
			info, err := os.Stat(actual)
			before, heldErr := d.sources.handle.Stat()
			if err != nil || heldErr != nil || !os.SameFile(info, before) {
				return nil, errUnsafe
			}
		}
		if err := d.sources.verify(); err != nil {
			return nil, err
		}
		return d.sources, nil
	}
	if err := d.verifyBoundary(); err != nil {
		return nil, err
	}
	if path != "" {
		abs, err := absoluteRoot(path)
		if err != nil {
			return nil, err
		}
		path = abs
	}
	dir, err := d.sourcesPath(path, create)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	handle, err := openDirectory(root, ".")
	if err != nil {
		return nil, errors.Join(err, root.Close())
	}
	s := &Sources{data: d, root: root, handle: handle, path: dir, selected: path}
	s.key, err = fileIdentity(handle)
	if err == nil {
		err = s.verify()
	}
	if err == nil {
		s.unlock, err = lockSources(handle, s.Identity())
	}
	if err != nil {
		return nil, errors.Join(err, s.close())
	}
	d.sources = s
	return s, nil
}

func (s *Sources) close() error {
	err := errors.Join(s.root.Close(), s.handle.Close())
	if s.unlock != nil {
		err = errors.Join(err, s.unlock())
	}
	return err
}

// 指定目录只解析不创建。缺省子目录从受控根打开，不能借助同名链接悄悄改换保存位置。
func (d *Data) sourcesPath(path string, create bool) (string, error) {
	if path != "" {
		return resolveDir(path)
	}
	if create {
		if err := d.root.Mkdir("sources", 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	info, err := d.root.Lstat("sources")
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errUnsafe
	}
	return resolveDir(filepath.Join(d.root.Name(), "sources"))
}

// verify 在文件动作前重新核对目录身份、库外暂存所在卷和相互独立性。
func (s *Sources) verify() error {
	opened, err := s.handle.Stat()
	if err != nil {
		return err
	}
	root, err := s.root.Stat(".")
	if err != nil || !os.SameFile(opened, root) {
		return errUnsafe
	}
	actual, err := resolveDir(s.path)
	if err != nil || actual != s.path {
		return errUnsafe
	}
	current, err := os.Lstat(s.path)
	if err != nil || !current.IsDir() || !os.SameFile(opened, current) {
		return errUnsafe
	}
	data, err := s.data.root.Stat(".")
	if err != nil || containsDir(opened, s.data.root.Name()) {
		return errUnsafe
	}
	if s.selected == "" {
		named, err := s.data.root.Lstat("sources")
		if err != nil || !named.IsDir() || !os.SameFile(named, opened) {
			return errUnsafe
		}
	} else {
		selected, err := os.Stat(s.selected)
		if err != nil || !os.SameFile(opened, selected) || containsDir(data, s.path) {
			return errUnsafe
		}
	}
	if err := s.data.verifyBoundary(); err != nil {
		return err
	}
	private, err := s.data.private.Open(".")
	if err != nil {
		return err
	}
	key, err := fileIdentity(private)
	if err = errors.Join(err, private.Close()); err != nil {
		return err
	}
	if key.volume != s.key.volume || key == s.key {
		return errUnsafe
	}
	return nil
}
