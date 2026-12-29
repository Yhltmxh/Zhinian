package library

import (
	"context"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func (l *Library) backupVault(ctx context.Context, permit policy.BackupPermit) (*local.Vault, error) {
	if !l.policy.BoundTo(l.data) || permit.Scope.Vault == "" {
		return nil, policy.ErrDenied
	}
	if err := l.policy.CheckBackup(ctx, permit); err != nil {
		return nil, err
	}
	v, err := l.data.OpenVault("")
	if err != nil || v.Identity() != permit.Scope.Vault {
		return nil, ErrUnavailable
	}
	return v, nil
}

// BackupFiles 仅列已批准主库内的选定类别。实际复制前由应用再逐项复核。
func (l *Library) BackupFiles(ctx context.Context, permit policy.BackupPermit) (local.BackupList, error) {
	v, err := l.backupVault(ctx, permit)
	if err != nil {
		return local.BackupList{}, err
	}
	inv, err := v.Inventory(ctx)
	if err != nil {
		return local.BackupList{}, err
	}
	return inv.ForBackup(permit.Scope.Attachments), nil
}

// BackupProtection 提供当前主库已核实的整份保护历史，保留失联项。没有历史时不凭正文重建。
func (l *Library) BackupProtection(ctx context.Context, permit policy.BackupPermit) ([]byte, error) {
	if !permit.Scope.History {
		return nil, policy.ErrDenied
	}
	v, err := l.backupVault(ctx, permit)
	if err != nil {
		return nil, err
	}
	b, rev, err := l.loadBook(v.Identity())
	if err != nil || rev == 0 {
		return nil, err
	}
	for _, f := range b.Files {
		if !local.AllowedBackupPath(f.Path, false) || f.Previous != "" && !local.AllowedBackupPath(f.Previous, false) {
			return nil, local.ErrBackupExcluded
		}
	}
	return local.BackupRecord(b)
}
