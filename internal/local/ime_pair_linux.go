package local

import (
	"context"
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func createIMEStage(target *libraryRoot, name string) (*os.File, error) {
	if err := makePrivate(target.root, name); err != nil {
		return nil, err
	}
	return openDirectory(target.root, name)
}

func guardIMEOutput(dir *os.Root, name string, size int64, expected Baseline, use imeUse) (*os.File, error) {
	return guardOutput(dir, name, size, expected, use == discardIME)
}

// Linux 只用于无并发外改的合成开发卷。最后一次取消查询后，再按目录句柄核对原件，
// 排他改名始终拒绝覆盖。目录项仍须按名操作，不能替代 NTFS 的句柄和共享方式验证。
func (t *IMETarget) finishIMEDirectory(ctx context.Context, space IMESpace, p IMEStamp, _ *imePair, use imeUse) (err error) {
	if err = ctx.Err(); err != nil {
		return err
	}
	current, err := t.lockStage(context.WithoutCancel(ctx), space, p, inspectIME)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, current.close()) }()
	if use == publishIME {
		if err = t.checkReceipts(context.WithoutCancel(ctx), space); err != nil {
			return err
		}
		return moveNew(t.dir.root, p.temporary(), t.dir.root, p.Operation)
	}
	remove := func(name string, file *os.File) error {
		info, statErr := file.Stat()
		named, nameErr := current.dir.Lstat(name)
		if statErr != nil || nameErr != nil || !os.SameFile(info, named) || !singleFile(file, info) {
			return errUnsafe
		}
		return current.dir.Remove(name)
	}
	if err = remove(imeDictionary, current.dict); err != nil {
		return err
	}
	if err = remove(imeTable, current.table); err != nil {
		return err
	}
	if err = t.check(space, &p.IMEFolder); err != nil {
		return err
	}
	return unix.Unlinkat(int(t.dir.handle.Fd()), p.temporary(), unix.AT_REMOVEDIR)
}

// 开发卷只以普通文件、权限与链接数核对两表，无 NTFS 具名数据流。
func imeStreams(*os.File, bool) bool { return true }
func imeOriginalFile(*os.File) bool  { return true }
