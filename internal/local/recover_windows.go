package local

import (
	"context"
	"errors"

	"golang.org/x/sys/windows"
)

// ErrNotReplaced 表示确认没有提交，原决定不能再次使用。
var ErrNotReplaced = errors.New("未替换笔记，请重新核对后再决定")

// ErrReplacementCleanup 表示已停止提交，私有临时件还需核对，不能按名称删除。
var ErrReplacementCleanup = errors.New("临时文件清理未完成，已保留现场")

// 停止的决定必须先落盘，再清理临时件。重试时从句柄核实文件并标记关闭时删除，
// 不在关闭后按原路径执行 Remove，防止误删已经占用该位置的其他文件。
func (s *editSite) clearPending(r replacementRecord) error {
	if err := missing(s.work, "actual"); err != nil {
		return err
	}
	if r.Capture != "" {
		if err := missing(s.work, r.Capture); err != nil {
			return err
		}
	}
	if err := missing(s.work, "pending"); err == nil {
		return nil
	}
	if r.Pending == "" {
		return ErrDamaged
	}
	if err := s.historical(r); err != nil {
		return err
	}
	f, err := lockVersion(s.work, "pending", r.Size, r.after(), windows.DELETE, windows.FILE_SHARE_READ)
	if err != nil {
		return err
	}
	remove := byte(1)
	err = windows.SetFileInformationByHandle(windows.Handle(f.Fd()), windows.FileDispositionInfo, &remove, 1)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return missing(s.work, "pending")
}

func (s *editSite) abandon(r replacementRecord, rev uint64) error {
	r.State = "abandoned"
	if err := s.vault.data.saveReplacement(r, rev); err != nil {
		return errors.Join(ErrReplacementUncertain, err)
	}
	return s.cleanup(r)
}

func (r replacementRecord) stoppedReason() error {
	if r.State == "stale" {
		return ErrReplacementChanged
	}
	return ErrNotReplaced
}

func (s *editSite) cleanup(r replacementRecord) error {
	reason := r.stoppedReason()
	if err := s.clearPending(r); err != nil {
		return errors.Join(reason, ErrReplacementCleanup)
	}
	return reason
}

// 已停止的操作只复查私有现场。原件已移走或手工修改，也不必读库才能补清理。
func (v *Vault) retryCleanup(r replacementRecord) (err error) {
	s := &editSite{vault: v.dir, parent: v.dir.root}
	defer func() { err = errors.Join(err, s.close()) }()
	if err := s.history(r.Write.Operation, false); err != nil || s.area != r.Area {
		return errors.Join(r.stoppedReason(), ErrReplacementCleanup)
	}
	return s.cleanup(r)
}

// 系统已捕获原件，但还来不及把备份定名。仅当当时的两个文件都能核实且目标空闲时，
// 补上私有区的一次排他改名。没有任何恢复分支可以重新替换主库正文。
func (s *editSite) confirmCapture(r replacementRecord) (Baseline, error) {
	d := s.vault.data
	if missing(s.work, r.Capture) != nil {
		previous, err := proofOf(s.work, r.Capture, r.OldSize, true)
		if err != nil || previous != r.Write.Before {
			return Baseline{}, d.afterAttempt(r, err)
		}
		if err := missing(s.work, "actual"); err != nil {
			return Baseline{}, d.afterAttempt(r, err)
		}
		if err := s.historical(r); err != nil {
			return Baseline{}, d.afterAttempt(r, err)
		}
		now, size, err := s.current()
		if err != nil || now != r.after() || size != r.Size {
			return Baseline{}, d.afterAttempt(r, err)
		}
		if err := moveNew(s.work, r.Capture, s.work, "actual"); err != nil {
			return Baseline{}, d.afterAttempt(r, err)
		}
	}
	return s.confirm(r)
}

// RecoverReplacement 供 library 在提交锁内按同一决定核对。检查未决现场时须有本库读权。
// 只补可证实的回执或私有备份，不生成提交句柄。返回的是写入当时的基线，不能当作现状。
// ErrNotReplaced 或 ErrReplacementChanged 可同时伴随 ErrReplacementCleanup，提示清理待办。
func (v *Vault) RecoverReplacement(ctx context.Context, w Replacement) (b Baseline, err error) {
	if err := ctx.Err(); err != nil {
		return Baseline{}, err
	}
	if !w.valid() || v.Identity() != w.Root {
		return Baseline{}, ErrReplacementChanged
	}
	d := v.dir.data
	r, rev, err := d.readReplacement(w.Operation)
	if err != nil {
		return Baseline{}, errors.Join(ErrReplacementUncertain, err)
	}
	if r.Write != w {
		return Baseline{}, ErrReplacementChanged
	}
	switch r.State {
	case "applied":
		return r.after(), nil
	case "frozen":
		return Baseline{}, ErrReplacementFrozen
	case "abandoned", "stale":
		return Baseline{}, v.retryCleanup(r)
	}
	s, err := v.reopenSite(r)
	if err != nil {
		if sharingError(err) {
			return Baseline{}, ErrReplacementBusy
		}
		return Baseline{}, d.freeze(r, rev)
	}
	defer func() {
		if closeErr := s.close(); closeErr != nil {
			b = Baseline{}
			err = errors.Join(err, ErrReplacementUncertain, closeErr)
		}
	}()
	if err := ctx.Err(); err != nil {
		return Baseline{}, err
	}
	if r.State == "attempt" && missing(s.work, "pending") == nil {
		return s.confirmCapture(r)
	}
	if r.Pending == "" {
		// 意图已写、暂存身份尚未登记。即使字节相同也不能按名称清理。
		err = errors.Join(missing(s.work, "pending"), missing(s.work, "actual"), s.historical(r))
		if err == nil {
			var current Baseline
			current, _, err = s.current()
			if err == nil && current != r.Write.Before {
				err = ErrReplacementChanged
			}
		}
	} else {
		err = s.beforeReplacement(r)
		if err == nil && r.Capture != "" {
			err = missing(s.work, r.Capture)
		}
	}
	if sharingError(err) {
		return Baseline{}, ErrReplacementBusy
	}
	if err != nil {
		return Baseline{}, d.freeze(r, rev)
	}
	if err := ctx.Err(); err != nil {
		return Baseline{}, err
	}
	return Baseline{}, s.abandon(r, rev)
}

// Discard 在提交锁内取消本实例尚未尝试的替换。只读写私有区，撤权后也不打开笔记。
// ErrNotReplaced 表示已取消。提交有可能开始时须保留现场，获准后再用 RecoverReplacement 核对。
func (t *StagedReplacement) Discard() error {
	if t == nil || t.used == nil || t.vault == nil {
		return ErrReplacementChanged
	}
	t.used.Store(true)
	v := t.vault
	d := v.dir.data
	r, rev, err := d.readReplacement(t.record.Write.Operation)
	if err != nil || r.Write != t.record.Write {
		return ErrReplacementUncertain
	}
	if r.State == "abandoned" || r.State == "stale" {
		return v.retryCleanup(r)
	}
	if rev != 2 || r != t.record {
		return ErrReplacementUncertain
	}
	r.State = "abandoned"
	if err := d.saveReplacement(r, rev); err != nil {
		return errors.Join(ErrReplacementUncertain, err)
	}
	return v.retryCleanup(r)
}
