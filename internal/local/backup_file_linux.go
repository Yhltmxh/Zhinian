package local

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
)

// 开发卷不具备 Windows 的共享模式，复核打开前后的名称、身份和内容。
func guardOutput(dir *os.Root, name string, size int64, expected Baseline, _ bool) (*os.File, error) {
	before, err := dir.Lstat(name)
	if err != nil || before.Size() != size || !singleFile(nil, before) {
		return nil, errors.Join(errUnsafe, err)
	}
	parent, err := openDirectory(dir, ".")
	if err != nil {
		return nil, err
	}
	mount, err := fileIdentity(parent)
	if err = errors.Join(err, parent.Close()); err != nil {
		return nil, err
	}
	f, err := openListed(dir, name)
	if err != nil {
		return nil, err
	}
	opened, statErr := f.Stat()
	key, keyErr := fileIdentity(f)
	if statErr != nil || keyErr != nil || key.id() != expected.Identity || !os.SameFile(before, opened) || !key.sameMount(mount) || !privateChild(f, opened) {
		return nil, errors.Join(errUnsafe, statErr, keyErr, f.Close())
	}
	sum := sha256.New()
	n, err := io.Copy(sum, io.LimitReader(f, size+1))
	after, statErr := dir.Lstat(name)
	if err != nil || statErr != nil || n != size || hex.EncodeToString(sum.Sum(nil)) != expected.Digest ||
		!os.SameFile(before, after) || !singleFile(f, after) || !before.ModTime().Equal(after.ModTime()) || !privateChild(f, after) {
		return nil, errors.Join(errUnsafe, err, statErr, f.Close())
	}
	return f, nil
}

// 调用者刚刚核准本机私有暂存区内的名字，开发卷按相对路径清理并关闭句柄。
func removeVerified(dir *os.Root, name string, file *os.File) error {
	return errors.Join(dir.Remove(name), file.Close())
}

func createPrivateOutput(dir *os.Root, name string) (*os.File, error) {
	return dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
}

func publishBackup(dir *os.Root, p BackupStamp, _ *os.File) error {
	return moveNew(dir, p.temporary(), dir, p.final())
}
