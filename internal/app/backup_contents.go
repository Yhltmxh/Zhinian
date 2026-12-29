package app

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"slices"

	"github.com/Yhltmxh/Zhinian/internal/archive"
	"github.com/Yhltmxh/Zhinian/internal/library"
	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 实际身份和目录链仅用于两次检查，不把可用作本机文件定位的对象持久化。
type backupInputs struct {
	files     []local.BackupEntry
	omissions BackupSummary
}

type backupSink func(name, format string, data []byte) error

// collectBackup 在安全点按各所有者的清单逐项复制。调用者已通过 BeginBackup 登记本次上下文。
func (a *App) collectBackup(ctx context.Context, permit policy.BackupPermit, z *backupZip) (backupInputs, error) {
	if z.manifest.Scope != permit.Scope {
		return backupInputs{}, policy.ErrDenied
	}
	inputs, err := a.visitBackup(ctx, permit, z.add)
	if err != nil {
		return backupInputs{}, err
	}
	summary := &z.manifest.Summary
	summary.Skipped = inputs.omissions.Skipped
	summary.Excluded = inputs.omissions.Excluded
	summary.Oversize = inputs.omissions.Oversize
	summary.Unselected = inputs.omissions.Unselected
	summary.Restricted = inputs.omissions.Restricted
	summary.Unverified = inputs.omissions.Unverified
	return inputs, nil
}

// checkBackupInputs 再向各所有者要一次相同范围，逐项重算摘要和文件身份。不能只比较修改时间。
func (a *App) checkBackupInputs(ctx context.Context, permit policy.BackupPermit, z *backupZip, initial backupInputs) error {
	i := 0
	expected := z.manifest.Members
	current, err := a.visitBackup(ctx, permit, func(name, format string, data []byte) error {
		if i >= len(expected) || expected[i] != (backupMember{Path: name, Format: format, Bytes: int64(len(data)), SHA256: checksum(data)}) {
			return ErrConflict
		}
		i++
		return nil
	})
	if err != nil {
		return err
	}
	if i != len(expected) || current.omissions != initial.omissions || !slices.Equal(initial.files, current.files) {
		return ErrConflict
	}
	return nil
}

// 逐文件读取和写 ZIP 在授权锁外完成。新的决定会取消上下文，交付每一项前再次检查。
func (a *App) visitBackup(ctx context.Context, permit policy.BackupPermit, emit backupSink) (backupInputs, error) {
	var inputs backupInputs
	count := &inputs.omissions
	scope := permit.Scope
	notes := library.New(a.data, a.policy)
	for _, kind := range []string{"vault", "sources"} {
		var list local.BackupList
		var err error
		switch {
		case kind == "vault" && scope.Vault != "":
			list, err = notes.BackupFiles(ctx, permit)
		case kind == "sources" && scope.Sources != "":
			list, err = a.archive.BackupFiles(ctx, permit)
		default:
			continue
		}
		if err != nil {
			return backupInputs{}, err
		}
		inputs.files = append(inputs.files, list.Files...)
		count.Skipped += list.Skipped
		count.Unselected += list.Unselected
		count.Excluded += list.Excluded
		count.Oversize += list.Oversize
		for _, file := range list.Files {
			if err := a.policy.CheckBackup(ctx, permit); err != nil {
				return backupInputs{}, err
			}
			data, _, err := file.Read(ctx)
			if errors.Is(err, local.ErrBackupExcluded) {
				count.Excluded++
				continue
			}
			if err != nil {
				return backupInputs{}, errors.Join(ErrDirectory, err)
			}
			if err := ctx.Err(); err != nil {
				return backupInputs{}, err
			}
			if err := emit(kind+"/"+file.Path(), "file", data); err != nil {
				return backupInputs{}, err
			}
		}
	}
	if scope.History {
		if err := a.visitHistory(ctx, permit, notes, count, emit); err != nil {
			return backupInputs{}, err
		}
	}
	return inputs, a.policy.CheckBackup(ctx, permit)
}

// 保存签收当时的可核对事实和进度，不带提交键、临时接收编号、执行入口或未获准的待办原话。
type pastTask struct {
	// Job 保留公共任务快照，恢复时不可直接作为可执行任务。
	Job Job `json:"job"`
	// Demo 仅在内置演示任务中保留已签收的样本。
	Demo jsontext.Value `json:"demo,omitzero"`
	// Root 是原文归档时实际获准的资料库身份。
	Root string `json:"root,omitzero"`
	// Grant 供对照历史决定，恢复不可复用。
	Grant string `json:"grant,omitzero"`
	// Versions 是全部可核实的归档条目，顺序与进度一一对应。
	Versions []archive.Ref `json:"versions,omitzero"`
}

// 无法隔离的记录跳过整项。授权变化、来源损坏和成品写入失败不能混作同一类缺项。
func (a *App) visitHistory(ctx context.Context, permit policy.BackupPermit, notes *library.Library, count *BackupSummary, emit backupSink) error {
	record := func(name, format string, data []byte, readErr error) (bool, error) {
		if err := a.policy.CheckBackup(ctx, permit); err != nil {
			return false, err
		}
		switch {
		case errors.Is(readErr, local.ErrBackupExcluded):
			count.Excluded++
		case errors.Is(readErr, policy.ErrDenied):
			count.Restricted++
		case readErr != nil:
			count.Unverified++
		case data == nil:
			return false, nil
		case len(data) > local.SnapshotLimit:
			count.Oversize++
		default:
			return true, emit("records/"+name+".json", format, data)
		}
		return false, nil
	}
	history, err := a.policy.BackupHistory(ctx, permit)
	if err != nil {
		return err
	}
	if _, err := record("policy", "policy-v1", history, nil); err != nil {
		return err
	}
	if permit.Scope.Vault != "" {
		data, err := notes.BackupProtection(ctx, permit)
		if _, err := record("vault", "vault-v1", data, err); err != nil {
			return err
		}
	}
	if permit.Scope.Sources != "" {
		data, err := a.archive.BackupProtection(ctx, permit)
		if _, err := record("readings", "readings-v1", data, err); err != nil {
			return err
		}
	}
	ids, err := a.data.SnapshotIDs("tasks")
	if err != nil {
		return ErrStorage
	}
	status, err := a.policy.Status()
	if err != nil {
		return err
	}
	categories := make(map[string]bool)
	seen := make(map[archive.Ref]bool)
	for _, id := range ids {
		if err := a.policy.CheckBackup(ctx, permit); err != nil {
			return err
		}
		r, j, err := a.load(id)
		if err != nil {
			count.Unverified++
			continue
		}
		past := pastTask{Job: j}
		if r.Kind == "demo" {
			past.Demo = r.Input
		} else {
			batch, err := r.batch()
			if err != nil {
				count.Unverified++
				continue
			}
			if batch.Root != permit.Scope.Sources {
				count.Restricted++
				continue
			}
			past.Root, past.Grant = batch.Root, batch.Grant
			for i, item := range j.Items {
				if item.Outcome != "done" && item.Outcome != "reused" {
					continue
				}
				ref := batch.Records[i].Ref
				included, known := seen[ref]
				if !known {
					evidence, err := a.archive.BackupEvidence(ctx, permit, ref)
					included, err = record("archive/"+ref.Scope(), "archive-v1", evidence, err)
					if err != nil {
						return err
					}
					seen[ref] = included
				}
				if included {
					past.Versions = append(past.Versions, ref)
					// 一个会话可有多个获准版本，当前分类只随其中一份可备份的证据保存。
					if digest := status.CategoryDigest(ref.ID); digest != "" && !categories[digest] {
						data, err := a.archive.BackupCategory(ctx, permit, ref)
						if _, err := record("categories/"+digest, "category-v1", data, err); err != nil {
							return err
						}
						categories[digest] = true
					}
				}
			}
			// 可单独带走已核实的证据，但不能把一个混合批次伪装成仅提交过获准部分。
			if len(past.Versions) != len(j.Items) {
				count.Restricted++
				continue
			}
		}
		data, err := local.BackupRecord(past)
		if _, err := record("tasks/"+id, "task-v1", data, err); err != nil {
			return err
		}
	}
	return nil
}
