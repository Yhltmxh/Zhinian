package local

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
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
		// 枚举同名项期间，已打开的上层目录可能离开授权根。只准在原位置建下一级。
		if err := s.verify(); err != nil {
			return nil, "", err
		}
		if parent != s.root && !stillChild(s.root, filepath.Base(parent.Name()), parent) {
			return nil, "", ErrSourceConflict
		}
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

// 受限根只保证相对访问。Windows 另持每一级不共享删除的目录句柄，直到发布与复读都结束。
type sourceFolder struct {
	// Root 是原会话目录的受限根，不能单凭它认定此刻仍在资料库内。
	*os.Root
	outer *os.Root
	held  []*os.File
}

// Close 一并释放两级目录和本次发布临时固定的私有目录，也用于打开到一半时收尾。
func (d *sourceFolder) Close() (err error) {
	if d.Root != nil {
		err = d.Root.Close()
	}
	if d.outer != nil {
		err = errors.Join(err, d.outer.Close())
	}
	for i := len(d.held) - 1; i >= 0; i-- {
		err = errors.Join(err, d.held[i].Close())
	}
	return err
}

func (d *sourceFolder) hold(dir *os.Root) error {
	f, err := openDirectory(dir, ".")
	if err != nil {
		return err
	}
	d.held = append(d.held, f)
	info, err := f.Stat()
	if err != nil || !sameDirectory(dir, info) {
		return errors.Join(ErrSourceConflict, err)
	}
	return nil
}

// 逐级从原根核对名称，不能只核对仍能访问的目录句柄。
func stillChild(parent *os.Root, name string, dir *os.Root) bool {
	info, err := parent.Lstat(name)
	return err == nil && sameDirectory(dir, info)
}

// 首份回执只证明原来核准的位置，不读取可能已被人工批注的正文。
func (s *Sources) originalFolder(w SourceWrite) (string, error) {
	if w.Alongside == "" {
		return "", nil
	}
	prior, err := s.data.savedCreation(w.Alongside)
	if err != nil || !prior.Done || !prior.Create.valid(s) || prior.Create.Alongside != "" ||
		path.Dir(prior.Create.Path) != path.Dir(w.Path) || prior.Create.Path == w.Path {
		return "", ErrSourceConflict
	}
	return prior.Folder, nil
}

// 返回最后一级句柄和两级父目录的组合身份。每次临近提交都从已锁定的库根重新进入。
func (s *Sources) folder(w SourceWrite, create bool) (dir *sourceFolder, id string, err error) {
	if !w.valid(s) {
		return nil, "", errUnsafe
	}
	if err := s.verify(); err != nil {
		return nil, "", err
	}
	expected, err := s.originalFolder(w)
	if err != nil {
		return nil, "", err
	}
	// 增量只能落在原先的两级目录中。目录不见时不补建。
	create = create && w.Alongside == ""
	parts := strings.Split(w.Path, "/")
	parent, outer, err := s.descend(s.root, parts[0], create)
	if err != nil {
		return nil, "", err
	}
	d := &sourceFolder{outer: parent}
	defer func() {
		if dir == nil {
			err = errors.Join(err, d.Close())
		}
	}()
	if err := d.hold(parent); err != nil || !stillChild(s.root, parts[0], parent) {
		return nil, "", errors.Join(ErrSourceConflict, err)
	}
	var inner string
	d.Root, inner, err = s.descend(parent, parts[1], create)
	if err != nil {
		return nil, "", err
	}
	if err := d.hold(d.Root); err != nil {
		return nil, "", err
	}
	if err := exactName(d.Root, parts[2]); err != nil {
		return nil, "", err
	}
	id = digest([]byte(outer + inner))
	if expected != "" && expected != id || !d.inPlace(s, w) {
		return nil, "", ErrSourceConflict
	}
	return d, id, nil
}

func (d *sourceFolder) inPlace(s *Sources, w SourceWrite) bool {
	parts := strings.Split(w.Path, "/")
	return stillChild(s.root, parts[0], d.outer) && stillChild(d.outer, parts[1], d.Root)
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
