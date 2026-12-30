package app

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

var errBackupCheck = errors.New("副本与校验清单不符")

// 只由既有执行循环持有。rev 和 record 始终对应最后一次明确落稳的状态，
// 即使写入时出错，也不许跳过一代或在另一个目标下重试。
type backupRun struct {
	app    *App
	record backupRecord
	rev    uint64
	file   *local.BackupFile
}

func (b *backupRun) save(next backupRecord) error {
	j, err := b.app.saveBackup(next, b.rev)
	if err != nil {
		return err
	}
	b.record, b.rev = next, j.Revision
	return nil
}

// 无法确定备份进度时要求重启核对，不能为恢复归档功能而忽略备份存储故障。
func (a *App) holdBackups() {
	a.mu.Lock()
	a.backupBlocked = true
	a.backup = ""
	a.mu.Unlock()
}

// runBackup 只在两个任务项之间执行本进程签收的操作，不把上一次启动的批准当作新任务。
func (a *App) runBackup(ctx context.Context) (result error) {
	a.mu.Lock()
	id := a.backup
	a.mu.Unlock()
	if id == "" {
		return nil
	}
	defer func() {
		a.mu.Lock()
		if result == nil {
			a.backup = ""
		}
		a.mu.Unlock()
	}()
	r, j, err := a.readBackup(id)
	if err != nil || j.State != "queued" {
		// 记录缺失或损坏时不补建，允许其余归档继续。
		return ErrIsolated
	}
	b := backupRun{app: a, record: r, rev: j.Revision}
	scan, done, err := a.policy.BeginBackup(ctx, r.permit())
	if err == nil {
		defer done()
		err = b.copy(scan)
	}
	return b.settle(ctx, err)
}

// copy 持久化截止点后才接触目标。先登记空暂存身份，避免凭名称处理其他操作留下的文件。
func (b *backupRun) copy(ctx context.Context) error {
	r := b.record
	target, err := b.app.data.BackupDestination()
	if err != nil || target.Identity() != r.Scope.Target {
		return local.ErrLibrary
	}
	r.State, r.Cutoff = "preparing", time.Now().UTC()
	if err := b.save(r); err != nil {
		return err
	}
	file, err := target.StageBackup(ctx, r.Command.id())
	if err != nil {
		return err
	}
	b.file = file
	r.State, r.Stamp = "copying", file.Stamp()
	if err := b.save(r); err != nil {
		return err
	}
	z := newBackupZip(file, r.Command.id(), r.Cutoff, r.Scope)
	before, err := b.app.collectBackup(ctx, r.permit(), z)
	if err != nil {
		return err
	}
	if err := z.finish(); err != nil {
		return err
	}
	reader, err := file.Seal(ctx)
	if err != nil {
		return err
	}
	if err := z.verify(ctx, reader, file.Stamp().Size); err != nil {
		return errors.Join(errBackupCheck, err)
	}
	if err := b.app.checkBackupInputs(ctx, r.permit(), z, before); err != nil {
		return err
	}
	return b.publish(ctx, z.manifest.Summary)
}

// 唯一允许改名的入口。慢复制、ZIP 校验和复扫已结束，在停服和撤权共用的锁内
// 复查原选择、签收与许可，先保存完整校验证据，最后一次性移动。出错后只允许核对。
func (b *backupRun) publish(ctx context.Context, summary BackupSummary) error {
	a, r := b.app, b.record
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped || a.backup != r.Command.id() {
		return ErrStopped
	}
	actual, err := a.backupScope(r.Command)
	if err != nil || actual != r.Scope {
		return local.ErrLibrary
	}
	unlock, err := a.policy.AcquireBackup(ctx, r.permit())
	if err != nil {
		return err
	}
	defer unlock()
	r.State, r.Stamp, r.Summary = "sealed", b.file.Stamp(), summary
	if err := b.save(r); err != nil {
		return err
	}
	return b.file.Publish(ctx)
}

func backupFailure(ctx context.Context, err error) string {
	switch {
	case errors.Is(err, local.ErrLibrary):
		return "target"
	case ctx.Err() != nil, errors.Is(err, ErrStopped):
		return "interrupted"
	case errors.Is(err, policy.ErrDenied), errors.Is(err, context.Canceled):
		return "withdrawn"
	case errors.Is(err, ErrConflict), errors.Is(err, ErrDirectory):
		return "changed"
	case errors.Is(err, local.ErrBackupLimit), errors.Is(err, local.ErrScanLimit):
		return "limit"
	case errors.Is(err, errBackupCheck):
		return "verification"
	default:
		return "storage"
	}
}

// settle 在进程结束、撤权或发布后均只核实已发生的事实。核验成品不授予读取正文、
// 重新改名或覆盖它的权限。仅活动进程知道写入前缀，强停后未知的非空暂存件留待核对。
func (b *backupRun) settle(ctx context.Context, cause error) error {
	r, stamp := b.record, b.record.Stamp
	review := b.rev == 2 && b.file == nil
	if b.file != nil {
		stamp = b.file.Stamp()
		if err := b.file.Close(); err != nil {
			review = true
			cause = errors.Join(cause, err)
		}
	}
	if stamp.File != "" {
		dest, err := b.app.data.BackupDestination()
		if err != nil || dest.Identity() != r.Scope.Target {
			review = true
			cause = local.ErrLibrary
		} else {
			if b.rev == 4 {
				// 改名可能已经发生，不能仅因调用报错或回执丢失就把副本当作未发布。
				err = dest.VerifyBackup(context.WithoutCancel(ctx), r.Stamp)
				if err == nil {
					r.State = "verified"
					return b.save(r)
				}
				if cause == nil || !errors.Is(err, os.ErrNotExist) {
					review = true
					cause = errBackupCheck
				}
			}
			if removed, err := dest.DiscardBackup(stamp); err != nil || !removed {
				review = true
			}
		}
	}
	r.State, r.Reason, r.Review = "failed", backupFailure(ctx, cause), review
	return b.save(r)
}

// 启动时独立核对每个旧任务，不唤醒旧批准。和启动过程中可能同时到达的新签收分开。
func (a *App) recoverBackups(ctx context.Context) error {
	a.mu.Lock()
	current := a.backup
	ids, _, err := a.data.BackupIDs()
	a.mu.Unlock()
	if err != nil {
		return ErrStorage
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return nil
		}
		if id == current {
			continue
		}
		r, j, err := a.readBackup(id)
		if err != nil || j.State == "failed" || j.State == "verified" {
			continue
		}
		b := backupRun{app: a, record: r, rev: j.Revision}
		if err := b.settle(ctx, ErrStopped); err != nil {
			return err
		}
	}
	return nil
}
