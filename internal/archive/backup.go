package archive

import (
	"context"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func (a *Archive) backupSources(ctx context.Context, permit policy.BackupPermit) (*local.Sources, error) {
	if !a.policy.BoundTo(a.data) || permit.Scope.Sources == "" {
		return nil, policy.ErrDenied
	}
	if err := a.policy.CheckBackup(ctx, permit); err != nil {
		return nil, err
	}
	s, err := a.data.OpenSources("", false)
	if err != nil || s.Identity() != permit.Scope.Sources {
		return nil, ErrUnverified
	}
	return s, nil
}

// BackupFiles 只列获准备份的磁盘阅读版和选定附件。私有原始证据仍需按版本核实。
func (a *Archive) BackupFiles(ctx context.Context, permit policy.BackupPermit) (local.BackupList, error) {
	s, err := a.backupSources(ctx, permit)
	if err != nil {
		return local.BackupList{}, err
	}
	inv, err := s.Inventory(ctx)
	if err != nil {
		return local.BackupList{}, err
	}
	return inv.ForBackup(permit.Scope.Attachments), nil
}

// BackupProtection 返回本资料库持久化的人工保护历史。不触发目录检查或补建记录。
func (a *Archive) BackupProtection(ctx context.Context, permit policy.BackupPermit) ([]byte, error) {
	if !permit.Scope.History {
		return nil, policy.ErrDenied
	}
	s, err := a.backupSources(ctx, permit)
	if err != nil {
		return nil, err
	}
	h, rev, err := a.loadReadings(s.Identity())
	if err != nil || rev == 0 {
		return nil, err
	}
	return local.BackupRecord(h)
}

// BackupEvidence 只导出已完成且本版可读的证据、映射和发布回执。保留本版完整原话，
// 即使增量引用另一版，也不能为恢复本版而连带复制未获准的其他正文。
func (a *Archive) BackupEvidence(ctx context.Context, permit policy.BackupPermit, ref Ref) ([]byte, error) {
	e, err := a.backupEvidence(ctx, permit, ref)
	if err != nil {
		return nil, err
	}
	return local.BackupRecord(e)
}

func (a *Archive) backupEvidence(ctx context.Context, permit policy.BackupPermit, ref Ref) (evidence, error) {
	if !permit.Scope.History {
		return evidence{}, policy.ErrDenied
	}
	s, err := a.backupSources(ctx, permit)
	if err != nil {
		return evidence{}, err
	}
	e, err := a.readable(ctx, ref)
	if err != nil {
		return evidence{}, err
	}
	if e.Write.Root != s.Identity() {
		return evidence{}, ErrUnverified
	}
	return e, nil
}

// BackupCategory 只备份本次可读原文关联的生效分类，未归类时无正文。
func (a *Archive) BackupCategory(ctx context.Context, permit policy.BackupPermit, ref Ref) ([]byte, error) {
	if _, err := a.backupEvidence(ctx, permit, ref); err != nil {
		return nil, err
	}
	s, err := a.policy.Status()
	if err != nil {
		return nil, err
	}
	c, err := a.category(ctx, ref, s)
	if err != nil || c.Schema == 0 {
		return nil, err
	}
	if err := a.policy.CheckBackup(ctx, permit); err != nil {
		return nil, err
	}
	return local.BackupRecord(c)
}
