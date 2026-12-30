package local

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type fileKey struct {
	volume uint64
	// mount 只在当前进程核对 Linux 的挂载边界，不写入跨次启动的身份。
	mount int
	value string
}

func (k fileKey) sameMount(other fileKey) bool {
	return k.volume == other.volume && k.mount == other.mount
}

func (k fileKey) id() string { return digest([]byte(fmt.Sprintf("%x:%s", k.volume, k.value))) }

// Sources 固定当前实例的资料库，目录句柄和锁随 Data 关闭。只能由 archive 在授权范围内写入。
type Sources struct{ *libraryRoot }

// 两库、备份和词表导出目标只共用身份、互斥和目录复核。只有两库能以 name 作默认子目录。
type libraryRoot struct {
	name     string
	data     *Data
	root     *os.Root
	handle   *os.File
	tree     treeLease
	key      fileKey
	path     string
	selected string
}

// Identity 返回实际目录的身份摘要，不含本机路径。任务冻结后改换库不能沿用旧写入决定。
func (s *libraryRoot) Identity() string { return s.key.id() }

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
	d.libraryMu.Lock()
	defer d.libraryMu.Unlock()
	if d.sources != nil {
		if err := d.sources.recheck(path); err != nil {
			return nil, err
		}
		return d.sources, nil
	}
	root, err := d.openLibrary("sources", path, create)
	if err != nil {
		return nil, err
	}
	d.sources = &Sources{root}
	return d.sources, nil
}

// 已持 libraryMu。显式请求的别名也必须指向先前挂载的同一目录。
func (s *libraryRoot) recheck(path string) error {
	if path != "" {
		actual, err := absoluteRoot(path)
		if err != nil {
			return err
		}
		info, err := os.Stat(actual)
		before, heldErr := s.handle.Stat()
		if err != nil || heldErr != nil || !os.SameFile(info, before) {
			return errUnsafe
		}
	}
	return s.verifyLocked()
}

func (d *Data) openLibrary(name, path string, create bool) (*libraryRoot, error) {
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
	dir, err := d.libraryPath(name, path, create)
	if err != nil {
		return nil, err
	}
	s, err := pinLibrary(name, path, dir)
	if err != nil {
		return nil, err
	}
	s.data = d
	if err = s.verifyLocked(); err == nil {
		err = s.finishLibraryLock()
	}
	if err != nil {
		return nil, errors.Join(err, s.close())
	}
	return s, nil
}

// 数据根可能在启动时创建。词表目录先占用整棵树，取得数据根后才补 Windows 锁文件。
func pinLibrary(name, path, dir string) (*libraryRoot, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	handle, err := openDirectory(root, ".")
	if err != nil {
		return nil, errors.Join(err, root.Close())
	}
	s := &libraryRoot{name: name, root: root, handle: handle, path: dir, selected: path}
	s.key, err = fileIdentity(handle)
	// 缺省子目录已由本实例的数据根排他持有。自选库仍须独立声明祖先。
	if err == nil && path != "" {
		err = s.tree.parents(dir)
	}
	if err == nil {
		err = s.claimLibrary()
	}
	if err != nil {
		return nil, errors.Join(err, s.close())
	}
	return s, nil
}

func (s *libraryRoot) close() error {
	err := errors.Join(s.root.Close(), s.handle.Close())
	return errors.Join(err, s.tree.close())
}

// 指定目录只解析不创建。缺省子目录从受控根打开，不能借助同名链接悄悄改换保存位置。
func (d *Data) libraryPath(name, path string, create bool) (string, error) {
	if path != "" {
		return resolveDir(path)
	}
	if create {
		if err := d.root.Mkdir(name, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	info, err := d.root.Lstat(name)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errUnsafe
	}
	return resolveDir(filepath.Join(d.root.Name(), name))
}

// verify 在文件动作前重新核对挂载和相互独立性。调用方不持挂载锁。
func (s *libraryRoot) verify() error {
	s.data.libraryMu.Lock()
	defer s.data.libraryMu.Unlock()
	return s.verifyLocked()
}

// Linux 上即使另一个目录的句柄仍可用，它也可能已被移入本目录。不能只看旧目录名。
func (s *libraryRoot) position() (os.FileInfo, error) {
	opened, err := s.handle.Stat()
	if err != nil {
		return nil, err
	}
	actual, err := resolveDir(s.path)
	if err != nil || actual != s.path {
		return nil, errUnsafe
	}
	current, err := os.Lstat(s.path)
	if err != nil || !current.IsDir() || !os.SameFile(opened, current) || !sameDirectory(s.root, opened) {
		return nil, errUnsafe
	}
	return opened, nil
}

func (s *libraryRoot) verifyLocked() error {
	if s.data.imeExport != nil && s != s.data.imeExport.dir {
		if _, err := imeSite(s.path); err != nil {
			return errUnsafe
		}
	}
	opened, err := s.position()
	if err != nil {
		return err
	}
	var peers []*libraryRoot
	if s.data.vault != nil {
		peers = append(peers, s.data.vault.dir)
	}
	if s.data.sources != nil {
		peers = append(peers, s.data.sources.libraryRoot)
	}
	if s.data.backup != nil {
		peers = append(peers, s.data.backup.dir)
	}
	if s.data.imeExport != nil {
		peers = append(peers, s.data.imeExport.dir)
	}
	for _, peer := range peers {
		if peer == s {
			continue
		}
		info, err := peer.position()
		if err != nil || containsDir(opened, peer.path) || containsDir(info, s.path) {
			return errUnsafe
		}
	}
	data, err := s.data.root.Stat(".")
	if err != nil || containsDir(opened, s.data.root.Name()) {
		return errUnsafe
	}
	if !libraryLocation(s.path) {
		return errUnsafe
	}
	if s.selected == "" {
		named, err := s.data.root.Lstat(s.name)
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
	// 资料库新建依赖数据根内的同卷私有区。备份和词表只在各自目的地内暂存，主库替换另核同卷。
	if s.name == "vault" || s.name == "backup" || s.name == "ime-export" {
		return nil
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

// Name 返回本次固定的实际目录末级名，不作为打开文件的参数。
func (s *libraryRoot) Name() string { return filepath.Base(s.path) }
