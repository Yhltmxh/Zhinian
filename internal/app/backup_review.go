package app

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"strings"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ReviewBackupCommand 仅确认用户核对过这份失败回执。不能重试、删除或校验外部文件。
type ReviewBackupCommand struct {
	// Decision 绑定页面所见的授权修订。决定键只用于此签收的人工核对。
	Decision
	// ID 必须是已有的备份签收号。
	ID string `json:"id"`
	// Report 是当前失败回执的指纹，原回执被替换时旧确认失效。
	Report string `json:"report"`
	// Confirm 必须明确为真，查看、刷新或关闭消息不代表已处理。
	Confirm bool `json:"confirm"`
}

func (c ReviewBackupCommand) valid() bool {
	id, ok := strings.CutPrefix(c.ID, "B")
	return ok && digestID.MatchString(id) && digestID.MatchString(c.Report) && c.Confirm &&
		commandKey.MatchString(c.RequestKey) && digestID.MatchString(c.ExpectedIdentity)
}

// 人工核对单独保存，不追加备份执行进度。旧程序仍将原回执识别为失败。
type backupReview struct {
	// Schema 只认首版。不能把未知格式当作尚未核对。
	Schema int `json:"schema"`
	// Command 用于核对原决定和回执，不能作为新的执行许可。
	Command ReviewBackupCommand `json:"command"`
}

// 只有从未创建过的人工记录允许首次提交。缺代、串号和旧回执都需要保留现场。
func (a *App) readReview(original BackupCommand, j BackupJob, head policy.Head) (ReviewBackupCommand, error) {
	// 必须能追到本次签收所用的策略。身份重建或修订退回签收前时保留待办。
	if original.ExpectedIdentity != head.Identity || original.ExpectedRevision >= head.Revision {
		return ReviewBackupCommand{}, ErrStorage
	}
	s, err := a.data.ReadSnapshot("backupreviews", j.ID)
	if errors.Is(err, os.ErrNotExist) {
		return ReviewBackupCommand{}, nil
	}
	var r backupReview
	if err != nil || s.Revision != 1 || json.Unmarshal(s.Body, &r, json.RejectUnknownMembers(true)) != nil ||
		r.Schema != 1 || !r.Command.valid() || r.Command.ID != j.ID || r.Command.Report != j.Report ||
		r.Command.ExpectedIdentity != head.Identity || r.Command.ExpectedRevision <= original.ExpectedRevision ||
		r.Command.ExpectedRevision > head.Revision {
		return ReviewBackupCommand{}, ErrStorage
	}
	return r.Command, nil
}

func (a *App) withReview(original BackupCommand, j BackupJob, head policy.Head) BackupJob {
	if j.Review {
		c, err := a.readReview(original, j, head)
		if err != nil {
			j.Report = ""
		} else {
			j.Reviewed = c.Confirm
		}
	}
	return j
}

// ReviewBackup 仅为需核对的失败签收保存一次人工确认。原决定可以重查，结果不明先刷新备份。
// 不访问目标目录、修改许可或唤醒工作循环，备份中的其他任务也不能借此改变进度。
func (a *App) ReviewBackup(ctx context.Context, c ReviewBackupCommand) error {
	if !c.valid() {
		return ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return ErrStopped
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.backupBlocked {
		return ErrStorage
	}
	if a.backup != "" {
		return ErrBackingUp
	}
	original, j, err := a.readBackup(c.ID)
	if err != nil {
		return err
	}
	if j.State != "failed" || !j.Review || j.Report != c.Report {
		return ErrConflict
	}
	head, err := a.policy.Head()
	if err != nil {
		return permissionError(err)
	}
	prior, err := a.readReview(original.Command, j, head)
	if err != nil {
		return err
	}
	if head != c.head() || (prior.Confirm && prior != c) {
		return ErrConflict
	}
	if prior.Confirm {
		return ctx.Err()
	}
	body, err := json.Marshal(backupReview{Schema: 1, Command: c})
	if err != nil {
		return ErrStorage
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := a.data.SaveSnapshot("backupreviews", j.ID, 0, body); err != nil {
		if errors.Is(err, local.ErrRevision) {
			return ErrConflict
		}
		return ErrStorage
	}
	return nil
}
