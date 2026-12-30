package local

import (
	"crypto/rand"
	"errors"
	"io"
	"os"
	"regexp"
)

// 私有记录只用程序生成的两段标识作路径。各平台都拒绝设备名、附加数据流和父级跳转。
var component = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,95}$`)
var device = regexp.MustCompile(`(?i)^(CON|NUL|AUX|PRN|COM[0-9]|LPT[0-9])$`)

func allowedName(name string) bool { return component.MatchString(name) && !device.MatchString(name) }

// 每次进入私有区都复查已打开目录，避免沿用启动时的权限结论。
func checkParent(parent *os.Root) error {
	f, err := parent.Open(".")
	if err != nil {
		return err
	}
	fi, err := f.Stat()
	if err != nil || !fi.IsDir() || !privateChild(f, fi) {
		return errors.Join(errUnsafe, err, f.Close())
	}
	return f.Close()
}

func childDir(parent *os.Root, name string, create bool) (*os.Root, error) {
	if !allowedName(name) {
		return nil, errUnsafe
	}
	if err := checkParent(parent); err != nil {
		return nil, err
	}
	if create {
		err := parent.Mkdir(name, 0700)
		if err == nil {
			err = syncDirectory(parent)
		}
		if err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, ErrDamaged
	}
	f, err := openDirectory(parent, name)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	safe := err == nil && os.SameFile(info, opened) && privateChild(f, opened)
	if err = errors.Join(err, f.Close()); err != nil || !safe {
		return nil, errors.Join(ErrDamaged, err)
	}
	r, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	after, err := r.Stat(".")
	if err != nil || !os.SameFile(info, after) {
		return nil, errors.Join(errUnsafe, err, r.Close())
	}
	return r, nil
}

// readPrivate 只读单个常规文件，拒绝链接及读取中超限。name 由调用者生成。
func readPrivate(dir *os.Root, name string, limit int64) ([]byte, error) {
	fi, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > limit {
		return nil, errUnsafe
	}
	f, err := dir.Open(name)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(fi, opened) || !singleFile(f, opened) || !privateChild(f, opened) {
		return nil, errors.Join(errUnsafe, err, f.Close())
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	err = errors.Join(err, f.Close())
	if int64(len(b)) != opened.Size() || int64(len(b)) > limit || err != nil {
		return nil, errors.Join(errUnsafe, err)
	}
	return b, nil
}

// 用与 os.File 相同的三个操作单独验证短写、同步失败和迟到的关闭错误。
type syncWriter interface {
	io.WriteCloser
	// Sync 在关闭前要求文件系统同步完整内容，失败不得替换正式记录。
	Sync() error
}

func writeAndClose(f syncWriter, p []byte) error {
	n, err := f.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// replacePrivate 仅适用于实例独占的私有文件。主库和资料库不能用这个覆盖条件。
func replacePrivate(dir *os.Root, name string, b []byte) error {
	if err := checkParent(dir); err != nil {
		return err
	}
	tmp := ".writing-" + rand.Text()
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	fi, err := f.Stat()
	if err != nil || !singleFile(f, fi) || !privateChild(f, fi) {
		return errors.Join(errUnsafe, err, f.Close(), dir.Remove(tmp))
	}
	if err = writeAndClose(f, b); err == nil {
		err = dir.Rename(tmp, name)
	}
	if err != nil {
		return errors.Join(err, dir.Remove(tmp))
	}
	return syncDirectory(dir)
}

// 目录句柄约束相对路径，但在允许改名的平台，整个目录仍可能离开原位置。
func sameDirectory(dir *os.Root, named os.FileInfo) bool {
	if named == nil || !named.IsDir() {
		return false
	}
	current, err := dir.Stat(".")
	return err == nil && os.SameFile(current, named)
}

// verifyBoundary 不能把位置不明返回成 os.ErrNotExist，否则上层可能按首次运行重建授权。
func (d *Data) verifyBoundary() error {
	// 即使最后一级仍是原目录，祖先也可能已被移入用户库，旧位置仅留一个链接。
	actual, err := resolveDir(d.selected)
	if err != nil || actual != d.root.Name() {
		return errUnsafe
	}
	root, err := os.Lstat(d.root.Name())
	if err != nil || !sameDirectory(d.root, root) {
		return errUnsafe
	}
	private, err := d.root.Lstat("private")
	if err != nil || !sameDirectory(d.private, private) {
		return errUnsafe
	}
	return checkParent(d.private)
}

func (d *Data) area(name string, create bool) (*os.Root, error) {
	if err := d.verifyBoundary(); err != nil {
		return nil, err
	}
	return childDir(d.private, name, create)
}
