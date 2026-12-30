package app

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ErrBackingUp 表示已有备份等待或进行中。只能查询、撤权或等它结束后重新提交。
var ErrBackingUp = errors.New("已有备份在进行，请完成后重试")

// BackupCommand 单次批准后由后台签收。选择号来自同一次查询，目录名和路径不能作为输入。
type BackupCommand struct {
	// Decision 绑定本次操作及用户看到的策略修订。
	Decision
	// Target 必须与当前启动固定的树外目的地一致。
	Target string `json:"target"`
	// Vault 是已选主库的选择号，未选时省略。
	Vault string `json:"vault,omitzero"`
	// Sources 是已选资料库的选择号，未选时省略。
	Sources string `json:"sources,omitzero"`
	// Attachments 另行同意复制所选库的支持附件。
	Attachments bool `json:"attachments"`
	// History 另行同意复制相关保护、任务、归档和授权历史。
	History bool `json:"history"`
}

func (c BackupCommand) valid() bool {
	return commandKey.MatchString(c.RequestKey) && digestID.MatchString(c.ExpectedIdentity) && digestID.MatchString(c.Target) &&
		(c.Vault != "" || c.Sources != "") && (c.Vault == "" || digestID.MatchString(c.Vault)) && (c.Sources == "" || digestID.MatchString(c.Sources))
}

func (c BackupCommand) id() string {
	return "B" + checksum([]byte("local\x00backup\x00"+c.RequestKey))
}

// BackupJob 只向已配对用户交付执行进度和校验结果，不能据以恢复任务或重用许可。
type BackupJob struct {
	// ID 同时确定独立成品名，不含本机路径。
	ID string `json:"id"`
	// Target 用于辨认本次启动能否定位原目的地。
	Target string `json:"target"`
	// Vault 表示用户是否选择了主库。
	Vault bool `json:"vault"`
	// Sources 表示用户是否选择了资料库。
	Sources bool `json:"sources"`
	// Attachments 表示原决定是否包含支持的附件。
	Attachments bool `json:"attachments"`
	// History 表示原决定是否包含私有历史。
	History bool `json:"history"`
	// Revision 是本次签收的持久进度修订，用于拒绝迟到状态。
	Revision uint64 `json:"revision"`
	// State 依次为 queued、preparing、copying、sealed、verified，非终态都可能进入 failed。
	State string `json:"state"`
	// Grant 仅在未结束时提供，用于停止新的复制和发布。
	Grant string `json:"grant,omitzero"`
	// Stopping 仅在查询未结束任务时标明单次许可已失效，最终发布情况仍以回执为准。
	Stopping bool `json:"stopping,omitzero"`
	// Created 是首次签收时刻。
	Created time.Time `json:"created"`
	// Updated 是最近状态落盘时刻，终态即处理完成时间。
	Updated time.Time `json:"updated"`
	// Cutoff 仅在已到达任务安全点后给出。
	Cutoff time.Time `json:"cutoff,omitzero"`
	// Summary 只交付发布时的校验计数，不承诺以后仍在原处。
	Summary *BackupSummary `json:"summary,omitzero"`
	// Size 是已校验成品的 ZIP 字节数。
	Size int64 `json:"size,omitzero"`
	// Digest 仅在已发布时提供整包 SHA-256，供用户独立核对。
	Digest string `json:"digest,omitzero"`
	// Reason 只提供固定失败原因码。
	Reason string `json:"reason,omitzero"`
	// Review 是失败时需要核对现场的原始标记，人工核对后仍保留。
	Review bool `json:"review"`
	// Report 标识待核对的失败回执。人工记录损坏时留空，保留待办并禁止覆盖。
	Report string `json:"report,omitzero"`
	// Reviewed 只表示用户已核对这份回执，不证明成品可用。
	Reviewed bool `json:"reviewed,omitzero"`
}

// BackupPanel 提供本次可选目录和历史签收。即使未指定目标也能查询既往结果。
type BackupPanel struct {
	// Locations 将许可修订和两个库的选择绑定在一起。
	Locations
	// Target 仅返回末级名称及目标选择号，无效时为空。
	Target Directory `json:"target"`
	// Jobs 按签收时间倒序，不因启动目标变化而隐藏原回执。
	Jobs []BackupJob `json:"jobs"`
	// Isolated 是无法核对的备份任务数，不能自动重做。
	Isolated int `json:"isolated"`
}

type backupRecord struct {
	// Schema 为本地任务记录版本，和 ZIP 清单独立。
	Schema int `json:"schema"`
	// Command 保存已确认的全部选择，供丢响应重交逐项比对。
	Command BackupCommand `json:"command"`
	// Scope 是同一次决定实际批准的目录身份和选择项。
	Scope policy.BackupScope `json:"scope"`
	// Grant 绑定同一次决定，不接受替换许可。
	Grant string `json:"grant"`
	// Created 仅在第一次签收时确定。
	Created time.Time `json:"created"`
	// State 与持久修订一一核对。
	State string `json:"state"`
	// Cutoff 是后台到达任务安全点的时间。
	Cutoff time.Time `json:"cutoff,omitzero"`
	// Stamp 先登记空件身份，内容校验后再登记完整摘要。
	Stamp local.BackupStamp `json:"stamp,omitzero"`
	// Summary 与校验摘要同代固定。
	Summary BackupSummary `json:"summary,omitzero"`
	// Reason 是未完成时的固定原因码。
	Reason string `json:"reason,omitzero"`
	// Review 说明还有现场需要核对，与已完成回执分开。
	Review bool `json:"review"`
}

func (r backupRecord) permit() policy.BackupPermit {
	return policy.BackupPermit{Scope: r.Scope, RequestKey: r.Command.RequestKey, Grant: r.Grant}
}

func (r backupRecord) view(s local.Snapshot) BackupJob {
	c := r.Command
	j := BackupJob{ID: c.id(), Target: c.Target, Vault: c.Vault != "", Sources: c.Sources != "", Attachments: c.Attachments, History: c.History,
		Revision: s.Revision, State: r.State, Created: r.Created, Updated: s.Updated, Cutoff: r.Cutoff, Reason: r.Reason, Review: r.Review}
	switch r.State {
	case "verified":
		j.Summary = &r.Summary
		j.Size = r.Stamp.Size
		j.Digest = r.Stamp.Digest
	case "failed":
		if r.Review {
			// 绑定完整签收、所选目标、失败原因与执行证据，不依赖展示时间。
			j.Report = checksum(s.Body)
		}
	default:
		j.Grant = r.Grant
	}
	return j
}

func (s BackupSummary) valid(scope policy.BackupScope, size int64) bool {
	for _, n := range []int{s.Vault, s.Sources, s.Records, s.Skipped, s.Excluded, s.Oversize, s.Unselected, s.Restricted, s.Unverified} {
		if n < 0 || n > 1<<31-1 {
			return false
		}
	}
	return s.Bytes >= 0 && s.Bytes < size && s.Vault+s.Sources+s.Records <= 50000 &&
		(s.Vault == 0 || scope.Vault != "") && (s.Sources == 0 || scope.Sources != "") && (s.Records == 0 || scope.History)
}

// 封存修订既用于最后交接也用于强停核对。不能靠单独的状态码认定文件已经发布。
func (r backupRecord) valid(id string, rev uint64) bool {
	c, s, p := r.Command, r.Scope, r.Stamp
	if r.Schema != 1 || !c.valid() || c.id() != id || r.Created.IsZero() || !r.permit().MatchesIdentity(c.ExpectedIdentity) || s.Target != c.Target ||
		s.Vault != "" && !digestID.MatchString(s.Vault) || s.Sources != "" && !digestID.MatchString(s.Sources) ||
		directoryID("vault", c.ExpectedIdentity, s.Vault) != c.Vault || directoryID("sources", c.ExpectedIdentity, s.Sources) != c.Sources ||
		s.Attachments != c.Attachments || s.History != c.History {
		return false
	}
	state := r.State
	if state == "failed" {
		switch r.Reason {
		case "withdrawn", "interrupted", "changed", "target", "limit", "storage", "verification":
		default:
			return false
		}
		if rev < 2 || rev > 5 {
			return false
		}
		rev--
		state = []string{"", "queued", "preparing", "copying", "sealed"}[rev]
	} else if r.Reason != "" || r.Review {
		return false
	}
	if (rev == 1) != r.Cutoff.IsZero() {
		return false
	}
	if rev <= 2 {
		return (rev == 1 && state == "queued" || rev == 2 && state == "preparing") && p == (local.BackupStamp{}) && r.Summary == (BackupSummary{})
	}
	if p.Target != s.Target || p.Operation != id || !digestID.MatchString(p.Area) || !digestID.MatchString(p.File) {
		return false
	}
	if rev == 3 {
		return state == "copying" && p.Size == 0 && p.Digest == "" && r.Summary == (BackupSummary{})
	}
	return (rev == 4 && state == "sealed" || rev == 5 && state == "verified") && digestID.MatchString(p.Digest) && p.Size > 0 && p.Size <= 512<<20 && r.Summary.valid(s, p.Size)
}

func (a *App) readBackup(id string) (backupRecord, BackupJob, error) {
	s, err := a.data.ReadSnapshot("backups", id)
	if errors.Is(err, os.ErrNotExist) {
		return backupRecord{}, BackupJob{}, ErrNotFound
	}
	var r backupRecord
	if err != nil || json.Unmarshal(s.Body, &r, json.RejectUnknownMembers(true)) != nil || !r.valid(id, s.Revision) {
		return backupRecord{}, BackupJob{}, ErrIsolated
	}
	return r, r.view(s), nil
}

func (a *App) saveBackup(r backupRecord, prior uint64) (BackupJob, error) {
	id := r.Command.id()
	if !r.valid(id, prior+1) {
		return BackupJob{}, ErrIsolated
	}
	data, err := json.Marshal(r)
	if err != nil {
		return BackupJob{}, ErrStorage
	}
	s, err := a.data.SaveSnapshot("backups", id, prior, data)
	if err != nil {
		return BackupJob{}, ErrStorage
	}
	return r.view(s), nil
}

func (a *App) backupTarget() Directory {
	dest, err := a.data.BackupDestination()
	if err != nil || !directoryName(dest.Name()) {
		return Directory{}
	}
	return Directory{ID: dest.Identity(), Name: dest.Name()}
}

// Backups 查询所选根、当前授权和每次备份的执行结果，不枚举或读取任何备份正文。
func (a *App) Backups(ctx context.Context) (BackupPanel, error) {
	a.mu.Lock()
	blocked := a.backupBlocked
	a.mu.Unlock()
	if blocked {
		return BackupPanel{}, ErrStorage
	}
	choices, err := a.Directories(ctx)
	if err != nil {
		return BackupPanel{}, err
	}
	view := BackupPanel{Locations: choices, Target: a.backupTarget()}
	ids, isolated, err := a.data.BackupIDs()
	view.Isolated = isolated
	if err != nil {
		return BackupPanel{}, ErrStorage
	}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return BackupPanel{}, err
		}
		r, j, err := a.readBackup(id)
		if err != nil {
			view.Isolated++
			continue
		}
		if j.Grant != "" {
			if err := a.policy.CheckBackup(ctx, r.permit()); errors.Is(err, policy.ErrDenied) {
				j.Stopping = true
			} else if err != nil {
				return BackupPanel{}, permissionError(err)
			}
		}
		view.Jobs = append(view.Jobs, a.withReview(r.Command, j, view.Head))
	}
	slices.SortFunc(view.Jobs, func(a, b BackupJob) int {
		if order := b.Created.Compare(a.Created); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	return view, nil
}

// 从同一选择号还原本次根身份。不能在重交时替用户接受改过的目录或扩大选项。
func (a *App) backupScope(c BackupCommand) (policy.BackupScope, error) {
	if a.backupTarget().ID != c.Target {
		return policy.BackupScope{}, ErrConflict
	}
	scope := policy.BackupScope{Target: c.Target, Attachments: c.Attachments, History: c.History}
	if c.Vault != "" {
		d, root := a.location("vault", c.ExpectedIdentity)
		if d.ID != c.Vault {
			return policy.BackupScope{}, ErrConflict
		}
		scope.Vault = root
	}
	if c.Sources != "" {
		d, root := a.location("sources", c.ExpectedIdentity)
		if d.ID != c.Sources {
			return policy.BackupScope{}, ErrConflict
		}
		scope.Sources = root
	}
	return scope, nil
}

// SubmitBackup 将单次决定连同实际目标和范围持久签收。原键同参只交回当前进度。
// 若只有批准没有可信的签收记录，拒绝据原批准补建或重新复制。
func (a *App) SubmitBackup(ctx context.Context, c BackupCommand) (BackupJob, error) {
	if !c.valid() {
		return BackupJob{}, ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return BackupJob{}, ErrStopped
	}
	if err := ctx.Err(); err != nil {
		return BackupJob{}, err
	}
	if a.backupBlocked {
		return BackupJob{}, ErrStorage
	}
	old, j, err := a.readBackup(c.id())
	if err == nil {
		if old.Command != c {
			return BackupJob{}, ErrConflict
		}
		if j.Review {
			head, err := a.policy.Head()
			if err != nil {
				return BackupJob{}, permissionError(err)
			}
			j = a.withReview(old.Command, j, head)
		}
		return j, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return BackupJob{}, err
	}
	if a.backup != "" {
		return BackupJob{}, ErrBackingUp
	}
	if a.scan != nil {
		return BackupJob{}, ErrScanning
	}
	if a.upload.cancel != nil {
		return BackupJob{}, ErrUploadBusy
	}
	scope, err := a.backupScope(c)
	if err != nil {
		return BackupJob{}, err
	}
	cmd := c.command(policy.Backup)
	cmd.Backup = &scope
	receipt, fresh, err := a.policy.Decide(ctx, cmd)
	if err != nil {
		return BackupJob{}, permissionError(err)
	}
	if !fresh {
		return BackupJob{}, ErrConflict
	}
	r := backupRecord{Schema: 1, Command: c, Scope: scope, Created: time.Now().UTC(), Grant: receipt.ID, State: "queued"}
	unlock, err := a.policy.AcquireBackup(ctx, r.permit())
	if err != nil {
		return BackupJob{}, permissionError(err)
	}
	defer unlock()
	return a.queueBackupLocked(r)
}

// 调用方持有任务锁和本次许可。只有第一代明确落稳才允许唤醒执行循环。
func (a *App) queueBackupLocked(r backupRecord) (BackupJob, error) {
	j, err := a.saveBackup(r, 0)
	if err != nil {
		// 发布后同步或关闭仍可能失败。此时重读能看到排队回执，却不能确定签收已落稳。
		a.backupBlocked = true
		return BackupJob{}, err
	}
	a.backup = j.ID
	a.notifyWorker()
	return j, nil
}
