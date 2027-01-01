package local

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
)

// ErrStageExpired 表示发布前本次暂存权失效，已按原身份清掉未发布件，旧代未变。
// 调用者可按同一修订另记无正文的回执，不可据此重发。
var ErrStageExpired = errors.New("暂存已结束")

const writingResponse = ".writing-response-"

// 文件名绑定原任务目录、创建的文件身份和全部预期字节。仅靠前缀或同名不构成删除依据。
func responseName(key string, base Baseline) string {
	return writingResponse + digest([]byte(key+"\x00"+base.Identity+"\x00"+base.Digest)) + "-" + base.Digest
}

// 先在进程退出时自动丢弃的文件里写完并同步，再允许以可查证的名字存活。
// 改名发布前仍检查关闭错误。完整但未发布的回答不能用作恢复来源。
func replaceResponse(dir *os.Root, key, name string, raw []byte, rev uint64, observe func(string, uint64), current func() bool) error {
	if err := checkParent(dir); err != nil {
		return err
	}
	f, err := newResponseFile(dir)
	if err != nil {
		return err
	}
	base, err := stageResponse(dir, f, key, raw, rev, observe)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if observe != nil {
		observe("attempts-sealed", rev)
	}
	// 关闭后即使名字没变也可能已换件。与清理相同，重新核实身份、单链接和所有字节。
	temporary := responseName(key, base)
	held, err := guardOutput(dir, temporary, int64(len(raw)), base, true)
	if err != nil {
		return err
	}
	// 同步和核验可能跨过许可截止秒。提交锁排除了并发撤权，但不能暂停时钟或任务取消。
	// 到此才持有按原身份核验的句柄，拒绝发布时只能移除这一件。
	if !current() {
		if err = removeVerified(dir, temporary, held); err != nil {
			return err
		}
		if err = syncDirectory(dir); err != nil {
			return err
		}
		return ErrStageExpired
	}
	if err = errors.Join(publishResponseFile(dir, held, temporary, name), held.Close()); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func stageResponse(dir *os.Root, f *os.File, key string, raw []byte, rev uint64, observe func(string, uint64)) (Baseline, error) {
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || !privateChild(f, fi) || fi.Size() != 0 {
		return Baseline{}, errors.Join(errUnsafe, err)
	}
	k, err := fileIdentity(f)
	if err != nil {
		return Baseline{}, err
	}
	base := Baseline{Identity: k.id(), Digest: digest(raw)}
	write := func(p []byte) error {
		n, e := f.Write(p)
		if e == nil && n != len(p) {
			return io.ErrShortWrite
		}
		return e
	}
	if observe != nil {
		if err = write(raw[:len(raw)-1]); err != nil {
			return Baseline{}, err
		}
		observe("attempts-writing", rev)
		raw = raw[len(raw)-1:]
	}
	if err = write(raw); err != nil {
		return Baseline{}, err
	}
	if err = f.Sync(); err != nil {
		return Baseline{}, err
	}
	return base, keepResponseFile(dir, f, responseName(key, base))
}

// DiscardResponseWrites 只在原尝试的私有目录清理已写完但未发布的临时件。
// 改过内容、替换过身份或具有别名的文件均保留。清理与写入共享目录锁。
func (d *Data) DiscardResponseWrites(id string) (err error) {
	if !validFingerprint(id) {
		return errUnsafe
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	parent, err := d.area("attempts", false)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, parent.Close()) }()
	dir, err := childDir(parent, id, false)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, writingResponse) {
			continue
		}
		stamp, sum, ok := strings.Cut(strings.TrimPrefix(name, writingResponse), "-")
		if !ok || !validFingerprint(stamp) || !validFingerprint(sum) {
			continue
		}
		err = errors.Join(err, discardResponseFile(dir, "attempts/"+id, name, sum))
	}
	return err
}

func discardResponseFile(dir *os.Root, key, name, sum string) error {
	fi, err := dir.Lstat(name)
	if err != nil || !fi.Mode().IsRegular() {
		return err
	}
	f, err := openListed(dir, name)
	if err != nil {
		return err
	}
	id, err := fileIdentity(f)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	base := Baseline{Identity: id.id(), Digest: sum}
	if name != responseName(key, base) {
		return nil
	}
	// 超限也可能是原件遭到扩写。按身份排除外来文件后再报损坏，不读取超限正文。
	if fi.Size() > SnapshotLimit+1024 {
		return ErrDamaged
	}
	held, err := guardOutput(dir, name, fi.Size(), base, true)
	if err != nil {
		return err
	}
	if err = removeVerified(dir, name, held); err != nil {
		return err
	}
	return syncDirectory(dir)
}

// ResponseAttemptIDs 仅供到期清理。即使个别入口不合规，也返回可逐项复核的尝试号并报告异常。
// 派发、去重、恢复与用量汇总仍须用严格的 SnapshotIDs，不得据此判定某个尝试不存在。
func (d *Data) ResponseAttemptIDs() ([]string, error) {
	entries, err := d.snapshotEntries("attempts")
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".pending-") || !allowedName(name) && entry.Type().IsRegular() {
			continue
		}
		if !entry.IsDir() || !validFingerprint(name) {
			err = ErrDamaged
			continue
		}
		ids = append(ids, name)
	}
	return ids, err
}
