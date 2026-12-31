package local

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"os"
	"strings"
)

const backupArea = "ZhinianBackups"
const backupLimit = 512 << 20

// ErrBackupLimit 表示整份副本将超过本次支持的容量，不能发布截断结果。
var ErrBackupLimit = errors.New("备份超过单份容量上限")

// BackupStamp 标识一次暂存或发布。只有持久化并核准的记录才能用于事后核对和清理。
type BackupStamp struct {
	// Operation 是业务签收号，固定为 B 和 64 位小写十六进制。
	Operation string `json:"operation"`
	// Target 绑定本次获准目录及其实际位置。
	Target string `json:"target"`
	// Area 是目标下私有目录的身份，避免清理同名目录里的文件。
	Area string `json:"area"`
	// File 在首次写入前固定，改名发布后仍须为同一文件。
	File string `json:"file"`
	// Size 是本次已写入的字节数，校验后才代表成品长度。
	Size int64 `json:"size"`
	// Digest 记录写入内容的 SHA-256。尚未写入时为空，仅能清理空文件。
	Digest string `json:"digest"`
}

func validBackupID(id string) bool {
	return len(id) == 65 && id[0] == 'B' && validFingerprint(id[1:])
}

func (p BackupStamp) temporary() string { return "." + p.Operation + ".part" }
func (p BackupStamp) final() string     { return p.Operation + ".zip" }

// BackupFile 属于单个后台任务。必须顺序写入、封存校验、发布，任意路径最后都要 Close。
type BackupFile struct{ *backupFileState }

// 复制外层值不产生第二次发布权，关闭与尝试状态也须共享。
type backupFileState struct {
	ctx       context.Context
	target    *BackupTarget
	area      *os.Root
	stamp     BackupStamp
	writer    syncWriter
	output    *os.File
	sum       hash.Hash
	failed    error
	sealed    *os.File
	checked   os.FileInfo
	attempted bool
}

// 只允许在目标的私有子目录中工作。不能把共享目录或另一挂载点当作本次暂存区。
func (t *BackupTarget) area(create bool, expected string) (*os.Root, string, error) {
	if err := t.dir.verify(); err != nil {
		return nil, "", err
	}
	dir, err := openPrivateName(t.dir.root, backupArea, create)
	if err != nil {
		return nil, "", err
	}
	handle, err := openDirectory(t.dir.root, backupArea)
	if err != nil {
		return nil, "", errors.Join(err, dir.Close())
	}
	info, statErr := handle.Stat()
	key, keyErr := fileIdentity(handle)
	err = errors.Join(statErr, keyErr, handle.Close())
	if err != nil || !key.sameMount(t.dir.key) || !sameDirectory(dir, info) || !create && key.id() != expected {
		return nil, "", errors.Join(errUnsafe, err, dir.Close())
	}
	return dir, key.id(), nil
}

// StageBackup 仅在本次目标已获批准后调用。只新建空文件，签收方应先保存身份再开始复制。
func (t *BackupTarget) StageBackup(ctx context.Context, operation string) (*BackupFile, error) {
	if !validBackupID(operation) {
		return nil, errUnsafe
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, id, err := t.area(true, "")
	if err != nil {
		return nil, err
	}
	p := BackupStamp{Operation: operation, Target: t.Identity(), Area: id}
	if err := missing(dir, p.final()); err != nil {
		return nil, errors.Join(err, dir.Close())
	}
	out, err := createPrivateOutput(dir, p.temporary())
	if err != nil {
		return nil, errors.Join(err, dir.Close())
	}
	info, statErr := out.Stat()
	key, keyErr := fileIdentity(out)
	if statErr != nil || keyErr != nil || !key.sameMount(t.dir.key) || !singleFile(out, info) || !privateChild(out, info) {
		return nil, errors.Join(errUnsafe, statErr, keyErr, out.Close(), dir.Close())
	}
	p.File = key.id()
	return &BackupFile{&backupFileState{ctx: ctx, target: t, area: dir, stamp: p, writer: out, output: out, sum: sha256.New()}}, nil
}

// 句柄可能仍能写入已经移走的文件。每批落盘前重查所在位置、实际权限和链接数。
func (f *BackupFile) writable() error {
	dir, _, err := f.target.area(false, f.stamp.Area)
	if err != nil {
		return err
	}
	actual, err := dir.Lstat(f.stamp.temporary())
	held, statErr := f.output.Stat()
	if err != nil || statErr != nil || !os.SameFile(actual, held) || held.Size() != f.stamp.Size ||
		excludedFile(held) || held.Mode().Perm()&0200 == 0 || !singleFile(f.output, held) || !privateChild(f.output, held) {
		return errors.Join(errUnsafe, err, statErr, dir.Close())
	}
	return dir.Close()
}

// Write 顺序累计实际写入的内容。取消、超出 512 MiB 或短写都会使整次备份失效。
func (f *BackupFile) Write(b []byte) (int, error) {
	if f.writer == nil {
		return 0, os.ErrClosed
	}
	if f.failed != nil {
		return 0, f.failed
	}
	if f.failed = f.ctx.Err(); f.failed != nil {
		return 0, f.failed
	}
	if int64(len(b)) > backupLimit-f.stamp.Size {
		f.failed = ErrBackupLimit
		return 0, f.failed
	}
	if f.failed = f.writable(); f.failed != nil {
		return 0, f.failed
	}
	n, err := f.writer.Write(b)
	f.stamp.Size += int64(n)
	_, _ = f.sum.Write(b[:n])
	if err == nil && n != len(b) {
		err = io.ErrShortWrite
	}
	f.failed = err
	return n, err
}

// Stamp 返回当前进度的独立副本。只有 Seal 成功且业务层复查清单后才能登记为待发布。
func (f *BackupFile) Stamp() BackupStamp {
	p := f.stamp
	if p.Size > 0 {
		p.Digest = hex.EncodeToString(f.sum.Sum(nil))
	}
	return p
}

// Close 释放本次句柄，不按路径猜测或删除遗留文件。可重复调用。
func (f *BackupFile) Close() (err error) {
	if f.writer != nil {
		err = f.writer.Close()
		f.writer = nil
	}
	if f.sealed != nil {
		err = errors.Join(err, f.sealed.Close())
		f.sealed = nil
	}
	if f.area != nil {
		err = errors.Join(err, f.area.Close())
		f.area = nil
	}
	return err
}

// Seal 同步后按文件身份、长度和实际摘要重新打开。返回的只读视图仅在 Close 前可用。
func (f *BackupFile) Seal(ctx context.Context) (io.ReaderAt, error) {
	if f.writer == nil || f.stamp.Size == 0 {
		return nil, errUnsafe
	}
	err := errors.Join(f.failed, f.ctx.Err(), ctx.Err(), f.writer.Sync(), f.writer.Close())
	f.writer = nil
	if err != nil {
		return nil, err
	}
	file, err := guardBackup(f.area, f.stamp.temporary(), f.Stamp(), true)
	if err != nil {
		return nil, err
	}
	info, statErr := file.Stat()
	if err = errors.Join(statErr, ctx.Err(), f.ctx.Err()); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	f.checked = info
	f.sealed = file
	return io.NewSectionReader(file, 0, info.Size()), nil
}

func (f *BackupFile) current(name string) error {
	info, err := f.area.Lstat(name)
	if err != nil || !os.SameFile(info, f.checked) || excludedFile(info) || info.Mode().Perm()&0200 == 0 || !singleFile(f.sealed, info) || info.Size() != f.checked.Size() ||
		!info.ModTime().Equal(f.checked.ModTime()) || !privateChild(f.sealed, info) {
		return errors.Join(errUnsafe, err)
	}
	return nil
}

// Publish 在调用者持有最终授权短锁时复核目标、目录和暂存原件。一次性改名，绝不覆盖。
// 返回错误时可能已经改名，须按已保存的 Stamp 核对成品，不能直接重试。
func (f *BackupFile) Publish(ctx context.Context) (err error) {
	if f.sealed == nil || f.attempted {
		return errUnsafe
	}
	f.attempted = true
	if err := errors.Join(f.ctx.Err(), ctx.Err()); err != nil {
		return err
	}
	dir, _, err := f.target.area(false, f.stamp.Area)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	if err := errors.Join(missing(dir, f.stamp.final()), f.current(f.stamp.temporary())); err != nil {
		return err
	}
	if err := publishBackup(dir, f.stamp, f.sealed); err != nil {
		return err
	}
	return errors.Join(syncDirectory(dir), f.current(f.stamp.final()))
}

func (t *BackupTarget) recordedArea(p BackupStamp) (*os.Root, error) {
	if p.Target != t.Identity() || !validBackupID(p.Operation) || !validFingerprint(p.File) || p.Size < 0 || p.Size > backupLimit ||
		(p.Size == 0 && p.Digest != "") || (p.Size > 0 && !validFingerprint(p.Digest)) {
		return nil, errUnsafe
	}
	dir, _, err := t.area(false, p.Area)
	return dir, err
}

func guardBackup(dir *os.Root, name string, p BackupStamp, change bool) (*os.File, error) {
	return guardOutput(dir, name, p.Size, Baseline{Identity: p.File, Digest: p.Digest}, change)
}

// VerifyBackup 只复核记录所指的成品。重新计算完整摘要，不能在授权短锁内调用。
func (t *BackupTarget) VerifyBackup(ctx context.Context, p BackupStamp) (err error) {
	if p.Size == 0 {
		return errUnsafe
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	dir, err := t.recordedArea(p)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	file, err := guardBackup(dir, p.final(), p, false)
	if err != nil {
		return err
	}
	return errors.Join(ctx.Err(), file.Close())
}

// DiscardBackup 仅清理本操作的原暂存件。只有本次实际删除时才返回真。
// 文件原本就不在不能证明从未发布。身份或内容无法证明时保留现场，绝不触碰成品。
func (t *BackupTarget) DiscardBackup(p BackupStamp) (removed bool, err error) {
	dir, err := t.recordedArea(p)
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	if missing(dir, p.temporary()) == nil {
		return false, nil
	}
	if p.Size == 0 {
		p.Digest = digest(nil)
	}
	file, err := guardBackup(dir, p.temporary(), p, true)
	if err != nil {
		return false, err
	}
	if err := removeVerified(dir, p.temporary(), file); err != nil {
		return false, err
	}
	return true, errors.Join(syncDirectory(dir), missing(dir, p.temporary()))
}

// BackupIDs 只返回可用作独立备份签收号的入口。异常名称只计数，不解析为路径或阻塞其他任务。
func (d *Data) BackupIDs() (ids []string, isolated int, err error) {
	entries, err := d.snapshotEntries("backups")
	if err != nil {
		return nil, 0, err
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".pending-") {
			continue
		}
		if !validBackupID(name) || !e.IsDir() {
			isolated++
			continue
		}
		ids = append(ids, name)
	}
	return ids, isolated, nil
}
