package local

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// ReplaceFileW 按路径操作，os.Root 约束访问但允许改名。到复读结束前，
// 同时持有每一级目录的禁止共享删除句柄，不能只锁最后一级。
type editSite struct {
	vault   *libraryRoot
	parent  *os.Root
	name    string
	parents string
	work    *os.Root
	area    string
	pins    []*os.File
}

func (s *editSite) close() error {
	var err error
	if s.parent != s.vault.root {
		err = s.parent.Close()
	}
	if s.work != nil {
		err = errors.Join(err, s.work.Close())
	}
	for i := len(s.pins) - 1; i >= 0; i-- {
		err = errors.Join(err, s.pins[i].Close())
	}
	return err
}

// 句柄与受限根要同时指向当前固定卷上的同一个目录，不能按同名的新目录续办旧请求。
func (s *editSite) pin(dir *os.Root) (string, error) {
	f, err := openDirectory(dir, ".")
	if err != nil {
		return "", err
	}
	s.pins = append(s.pins, f)
	info, err := f.Stat()
	if err != nil || !sameDirectory(dir, info) || excludedFile(info) {
		return "", errors.Join(errUnsafe, err)
	}
	key, err := fileIdentity(f)
	if err != nil || !key.sameMount(s.vault.key) {
		return "", errors.Join(errUnsafe, err)
	}
	actual, err := normalizedName(windows.Handle(f.Fd()))
	if err != nil || actual != `\\?\`+filepath.Clean(dir.Name()) {
		return "", errors.Join(errUnsafe, err)
	}
	return key.id(), nil
}

func (v *Vault) noteSite(rel string) (result *editSite, err error) {
	if !DiscoverablePath(rel) || !strings.EqualFold(path.Ext(rel), ".md") {
		return nil, errUnsafe
	}
	if err := v.dir.verify(); err != nil {
		return nil, err
	}
	s := &editSite{vault: v.dir, parent: v.dir.root, name: path.Base(rel), parents: v.Identity()}
	defer func() {
		if result == nil {
			err = errors.Join(err, s.close())
		}
	}()
	for folder, rest, more := strings.Cut(rel, "/"); more; folder, rest, more = strings.Cut(rest, "/") {
		if err := exactName(s.parent, folder); err != nil {
			return nil, err
		}
		dir, id, err := v.dir.openFolder(s.parent, folder)
		if err != nil {
			return nil, err
		}
		old := s.parent
		s.parent = dir
		if old != v.dir.root {
			if err := old.Close(); err != nil {
				return nil, err
			}
		}
		current, err := s.pin(dir)
		if err != nil || id != current || reservedDirectory(dir) {
			return nil, errors.Join(errUnsafe, err)
		}
		s.parents = digest([]byte(s.parents + id))
	}
	if err := exactName(s.parent, s.name); err != nil {
		return nil, err
	}
	return s, nil
}

// 每个操作有自己的历史目录。只在首次准备时排他创建，恢复不得补出丢失的现场。
func (s *editSite) history(operation string, create bool) (err error) {
	if !allowedName(operation) || s.work != nil {
		return errUnsafe
	}
	d := s.vault.data
	root, err := d.area("history", create)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	if _, err := s.pin(root); err != nil {
		return err
	}
	if create {
		if err := root.Mkdir(operation, 0700); err != nil {
			return err
		}
	}
	work, err := childDir(root, operation, false)
	if err != nil {
		return err
	}
	s.work = work
	s.area, err = s.pin(work)
	return err
}

// 先核对完整路径和文件属性，再从同一受限目录读取。实际备份会保留原件权限，
// 原件存在其他读取者时无法证明移入私有区仍安全，只允许预览。
func (s *editSite) current() (Baseline, int64, error) {
	if err := s.vault.verify(); err != nil {
		return Baseline{}, 0, err
	}
	fi, err := s.parent.Lstat(s.name)
	if err != nil {
		return Baseline{}, 0, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > SnapshotLimit || excludedFile(fi) || fi.Mode().Perm()&0200 == 0 {
		return Baseline{}, 0, errUnsafe
	}
	f, key, err := s.vault.checkedFile(s.parent, s.name, fi)
	if err != nil {
		return Baseline{}, 0, err
	}
	safe := privateChild(f, fi)
	if err := f.Close(); err != nil || !safe {
		return Baseline{}, 0, errors.Join(errUnsafe, err)
	}
	proof, err := proofOf(s.parent, s.name, fi.Size(), true)
	if err != nil || proof.Identity != key.id() {
		return Baseline{}, 0, errors.Join(ErrReplacementChanged, err)
	}
	return proof, fi.Size(), nil
}

// 历史和待提交副本分开保存，保留拟写字节用于目标在替换后再被外改的情形。
// 失败留下身份未登记的现场，不按文件名删除。
func (s *editSite) writeVersion(name string, body []byte, expected string) (string, error) {
	if err := checkParent(s.work); err != nil {
		return "", err
	}
	f, err := s.work.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	key, err := fileIdentity(f)
	info, statErr := f.Stat()
	if err != nil || statErr != nil || !key.sameMount(s.vault.key) || !singleFile(f, info) || !privateChild(f, info) {
		return "", errors.Join(errUnsafe, err, statErr, f.Close())
	}
	if err := writeAndClose(f, body); err != nil {
		return "", err
	}
	after, err := proofOf(s.work, name, int64(len(body)), true)
	if err != nil || after.Identity != key.id() || after.Digest != expected {
		return "", errors.Join(ErrDamaged, err)
	}
	return key.id(), nil
}
