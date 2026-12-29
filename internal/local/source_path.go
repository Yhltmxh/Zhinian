package local

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
)

// 用户标题、消息键与导出条目都不能参与文件名。拒绝系统保留名、流和含跳转的组件。
func (w SourceWrite) valid(s *Sources) bool {
	parts := strings.Split(w.Path, "/")
	if len(parts) != 3 || !allowedName(parts[0]) || !allowedName(parts[1]) {
		return false
	}
	base, ok := strings.CutSuffix(parts[2], ".md")
	_, err := hex.DecodeString(w.Record)
	return s.name == "sources" && ok && (base == "对话" || allowedName(base)) && allowedName(w.Operation) &&
		(w.Alongside == "" || allowedName(w.Alongside) && w.Alongside != w.Operation) &&
		w.Root == s.Identity() && len(w.Record) == 64 && err == nil && strings.ToLower(w.Record) == w.Record
}

// 对大小写敏感的开发卷也拒绝与 Windows 上同名的另一项。实际提交仍须排他。
func exactName(dir *os.Root, name string) error {
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() != name && strings.EqualFold(strings.TrimRight(entry.Name(), " ."), name) {
			return ErrSourceConflict
		}
	}
	return nil
}

// 用户可读库不要求整棵树为私有目录，但不得跟随任意中间链接或跨卷挂载点。
func (s *Sources) descend(parent *os.Root, name string, create bool) (*os.Root, string, error) {
	if err := exactName(parent, name); err != nil {
		return nil, "", err
	}
	if create {
		err := parent.Mkdir(name, 0700)
		if err == nil {
			err = syncDirectory(parent)
		}
		if err != nil && !errors.Is(err, os.ErrExist) {
			return nil, "", err
		}
	}
	return s.openFolder(parent, name)
}

// 枚举与创建共同核实每一级实际目录。打开目录句柄和受限根之间也不得改变身份。
func (s *libraryRoot) openFolder(parent *os.Root, name string) (*os.Root, string, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, "", err
	}
	if !info.IsDir() {
		return nil, "", ErrSourceConflict
	}
	f, err := openDirectory(parent, name)
	if err != nil {
		return nil, "", err
	}
	held, err := f.Stat()
	if err != nil || !os.SameFile(info, held) {
		return nil, "", errors.Join(ErrSourceConflict, f.Close())
	}
	key, err := fileIdentity(f)
	if err = errors.Join(err, f.Close()); err != nil {
		return nil, "", err
	}
	if !key.sameMount(s.key) {
		return nil, "", ErrSourceConflict
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return nil, "", err
	}
	if !sameDirectory(dir, info) {
		return nil, "", errors.Join(ErrSourceConflict, dir.Close())
	}
	return dir, key.id(), nil
}

// 返回最后一级句柄和两级父目录的组合身份。每次临近提交都从已锁定的库根重新进入。
func (s *Sources) folder(w SourceWrite, create bool) (dir *os.Root, id string, err error) {
	if !w.valid(s) {
		return nil, "", errUnsafe
	}
	if err := s.verify(); err != nil {
		return nil, "", err
	}
	var expected string
	if w.Alongside != "" {
		// 目录可以被移走、同名重建，也可能只有外层目录被替换。首次核对、暂存、发布、
		// 复读必须同属原回执中的两级目录。允许原文件有人工批注，不读取它的正文。
		prior, err := s.data.savedCreation(w.Alongside)
		if err != nil || !prior.Done || !prior.Create.valid(s) || prior.Create.Alongside != "" ||
			path.Dir(prior.Create.Path) != path.Dir(w.Path) || prior.Create.Path == w.Path {
			return nil, "", ErrSourceConflict
		}
		expected, create = prior.Folder, false
	}
	parts := strings.Split(w.Path, "/")
	parent, outer, err := s.descend(s.root, parts[0], create)
	if err != nil {
		return nil, "", err
	}
	dir, inner, err := s.descend(parent, parts[1], create)
	if err = errors.Join(err, parent.Close()); err != nil {
		if dir != nil {
			err = errors.Join(err, dir.Close())
		}
		return nil, "", err
	}
	if err = exactName(dir, path.Base(w.Path)); err != nil {
		return nil, "", errors.Join(err, dir.Close())
	}
	id = digest([]byte(outer + inner))
	if expected != "" && expected != id {
		return nil, "", errors.Join(ErrSourceConflict, dir.Close())
	}
	return dir, id, nil
}

// proofOf 比较实际文件身份和完整摘要。限制读取尺寸，不能因文件被替换而读取任意大内容。
func proofOf(dir *os.Root, name string, size int64, private bool) (b Baseline, err error) {
	fi, err := dir.Lstat(name)
	if err != nil {
		return b, err
	}
	if !fi.Mode().IsRegular() || fi.Size() != size {
		return b, ErrSourceConflict
	}
	f, err := dir.Open(name)
	if err != nil {
		return b, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(fi, opened) || !singleFile(f, opened) || private && !privateChild(f, opened) {
		return b, ErrSourceConflict
	}
	key, err := fileIdentity(f)
	if err != nil {
		return b, err
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, size+1))
	if err != nil {
		return b, err
	}
	after, err := dir.Lstat(name)
	if err != nil || n != size || !os.SameFile(opened, after) || !singleFile(f, after) || after.Size() != size || !after.ModTime().Equal(opened.ModTime()) {
		return b, ErrSourceConflict
	}
	return Baseline{Identity: key.id(), Digest: hex.EncodeToString(h.Sum(nil))}, nil
}
