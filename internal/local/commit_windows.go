package local

import (
	"context"
	"crypto/rand"
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// ErrReplacementFrozen 表示现场证据冲突，保留所有版本且不能自动回滚。
var ErrReplacementFrozen = errors.New("替换现场待核对，已暂停此笔记的修改")

// ErrReplacementBusy 表示笔记正被占用。释放后仍须由所有者重新核对提交条件。
var ErrReplacementBusy = errors.New("文件正被占用，请稍后重新检查")

// ErrReplacementUncertain 表示无法可靠保存结果，需要只读核对，不能重放替换。
var ErrReplacementUncertain = errors.New("替换结果需要核对，不能重复提交")

func sharingError(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}

// reopenSite 只进入原目录及原操作现场。检查后目录句柄留给调用方，直到复读结束。
func (v *Vault) reopenSite(r replacementRecord) (*editSite, error) {
	if r.Write.Root != v.Identity() {
		return nil, ErrReplacementChanged
	}
	s, err := v.noteSite(r.Write.Path)
	if err != nil {
		return nil, err
	}
	if s.parents != r.Parents {
		return nil, errors.Join(ErrReplacementChanged, s.close())
	}
	if err := s.history(r.Write.Operation, false); err != nil || s.area != r.Area {
		return nil, errors.Join(ErrDamaged, err, s.close())
	}
	return s, nil
}

func (s *editSite) historical(r replacementRecord) error {
	if err := checkParent(s.work); err != nil {
		return err
	}
	previous, err := proofOf(s.work, "previous", r.OldSize, true)
	if err != nil || previous.Identity != r.Previous || previous.Digest != r.Write.Before.Digest {
		return errors.Join(ErrDamaged, err)
	}
	proposal, err := proofOf(s.work, "proposal", r.Size, true)
	if err != nil || proposal.Identity != r.Proposal || proposal.Digest != r.Write.Digest {
		return errors.Join(ErrDamaged, err)
	}
	return nil
}

func (r replacementRecord) after() Baseline {
	return Baseline{Identity: r.Pending, Digest: r.Write.Digest}
}

// 临近系统替换时目标最后核对。即使暂存和目标内容正确，同字节的新对象也不能接管原身份。
func (s *editSite) beforeReplacement(r replacementRecord) error {
	if err := s.historical(r); err != nil {
		return err
	}
	if err := missing(s.work, "actual"); err != nil {
		return errors.Join(ErrDamaged, err)
	}
	pending, err := proofOf(s.work, "pending", r.Size, true)
	if err != nil || pending != r.after() {
		return errors.Join(ErrDamaged, err)
	}
	before, size, err := s.current()
	if err != nil || before != r.Write.Before || size != r.OldSize {
		return errors.Join(ErrReplacementChanged, err)
	}
	return nil
}

// 已确定出现冲突时，即使终态写入失败，旧记录仍占用目标。不能报告部分成功。
func (d *Data) freeze(r replacementRecord, rev uint64) error {
	r.State = "frozen"
	return errors.Join(ErrReplacementFrozen, d.saveReplacement(r, rev))
}

func (d *Data) stopBeforeReplace(r replacementRecord, rev uint64, err error) error {
	if sharingError(err) {
		return ErrReplacementBusy
	}
	if errors.Is(err, ErrDamaged) {
		return d.freeze(r, rev)
	}
	r.State = "stale"
	return errors.Join(ErrReplacementChanged, d.saveReplacement(r, rev))
}

// 在系统调用前单独记录已开始提交，避免把只准备过、从未尝试过的暂存误认成已写入。
func (t *StagedReplacement) start(ctx context.Context) (result *editSite, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if t == nil || t.vault == nil {
		return nil, ErrReplacementChanged
	}
	d := t.vault.dir.data
	r, rev, err := d.readReplacement(t.record.Write.Operation)
	if err != nil {
		return nil, err
	}
	if r != t.record || rev != 2 && r.State != "attempt" {
		return nil, ErrReplacementChanged
	}
	s, err := t.vault.reopenSite(r)
	if err != nil {
		return nil, d.stopBeforeReplace(r, rev, err)
	}
	defer func() {
		if result == nil {
			err = errors.Join(err, s.close())
		}
	}()
	if err := s.beforeReplacement(r); err != nil {
		return nil, d.stopBeforeReplace(r, rev, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if rev == 2 {
		r.State = "attempt"
		r.Capture = "B" + rand.Text()
		if err := d.saveReplacement(r, rev); err != nil {
			return nil, err
		}
		t.record = r
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s, nil
}

// 已进入系统替换后遇到共享冲突，只能稍后重查回执，不能重新发起替换。
func (d *Data) afterAttempt(r replacementRecord, err error) error {
	if sharingError(err) {
		return errors.Join(ErrReplacementUncertain, ErrReplacementBusy)
	}
	return d.freeze(r, 3)
}

// 核对实际被移入和移出的两个版本。只看到新内容不能证明系统捕获了审阅时的旧文件。
func (s *editSite) confirm(r replacementRecord) (Baseline, error) {
	d := s.vault.data
	if err := s.historical(r); err != nil {
		return Baseline{}, d.afterAttempt(r, err)
	}
	if err := missing(s.work, r.Capture); err != nil {
		return Baseline{}, d.afterAttempt(r, err)
	}
	if err := missing(s.work, "pending"); err != nil {
		return Baseline{}, d.afterAttempt(r, err)
	}
	old, err := proofOf(s.work, "actual", r.OldSize, true)
	if err != nil || old != r.Write.Before {
		return Baseline{}, d.afterAttempt(r, err)
	}
	after, size, err := s.current()
	if err != nil || after != r.after() || size != r.Size {
		return Baseline{}, d.afterAttempt(r, err)
	}
	r.State = "applied"
	if err := d.saveReplacement(r, 3); err != nil {
		return Baseline{}, errors.Join(ErrReplacementUncertain, err)
	}
	return after, nil
}

func (t *StagedReplacement) install(ctx context.Context, s *editSite) (Baseline, error) {
	paths, pending, err := s.guardReplacement(t.record)
	if err != nil {
		return Baseline{}, s.vault.data.stopBeforeReplace(t.record, 3, err)
	}
	return t.swap(ctx, s, paths, pending)
}

// 逐一核对最终路径和权限，尤其防止保留着原件句柄时，原名已指向另一份文件。
func (t *StagedReplacement) swap(ctx context.Context, s *editSite, paths swapPaths, pending *os.File) (Baseline, error) {
	if err := ctx.Err(); err != nil {
		return Baseline{}, errors.Join(err, pending.Close())
	}
	if err := s.checkHandoff(t.record); err != nil {
		return Baseline{}, errors.Join(s.vault.data.stopBeforeReplace(t.record, 3, err), pending.Close())
	}
	// ReplaceFileW 必须独占待移入文件。此处释放后不再执行其他文件检查或上下文回调。
	if err := pending.Close(); err != nil {
		return Baseline{}, s.vault.data.freeze(t.record, 3)
	}
	return t.applyAndConfirm(s, paths)
}

// 返回码不能代替现场证据。只有明确的共享冲突且两端仍原样可核对时，才允许稍后复查。
func (t *StagedReplacement) applyAndConfirm(s *editSite, paths swapPaths) (Baseline, error) {
	r := t.record
	err := paths.apply()
	if err != nil {
		if sharingError(err) && s.beforeReplacement(r) == nil {
			return Baseline{}, ErrReplacementBusy
		}
		return Baseline{}, s.vault.data.afterAttempt(r, err)
	}
	return s.confirm(r)
}

// Commit 只供 library 在同一提交锁内、复查本次许可、取消和确认后调用，禁止并发。
// 成功表示已核对备份和新目标并保存回执。只有占用可释放锁后用原指针再核对，其他失败均不得重放。
func (t *StagedReplacement) Commit(ctx context.Context) (b Baseline, err error) {
	if t == nil || t.used == nil || t.used.Swap(true) {
		return Baseline{}, ErrReplacementChanged
	}
	defer func() {
		if errors.Is(err, ErrReplacementBusy) && !errors.Is(err, ErrReplacementUncertain) && ctx.Err() == nil {
			t.used.Store(false)
		}
	}()
	s, err := t.start(ctx)
	if err != nil {
		return Baseline{}, err
	}
	defer func() {
		if closeErr := s.close(); closeErr != nil {
			b = Baseline{}
			err = errors.Join(err, ErrReplacementUncertain, closeErr)
		}
	}()
	return t.install(ctx, s)
}
