package app

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"slices"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/ime"
	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ErrIMETarget 表示目标未知、与原选择不一致或有未核实内容，不得发起新的导出。
var ErrIMETarget = errors.New("请核对词表导出目录、已有文件和待核对任务")

// ErrIMEFresh 表示重建后须另选独立空目录，旧目标上的批准不能沿用。
var ErrIMEFresh = errors.New("重建的词表须另选独立空目录")

// IMEExportQuery 固定一次操作和用户核对的部署口径。查询不接收文件、路径或正文。
type IMEExportQuery struct {
	// Decision 固定预览时已知的策略身份、修订和本批键。
	Decision
	// Revision 是当前保存修订，选旧版回退也须核对。
	Revision uint64 `json:"revision"`
	// Target 来自本次启动已固定的目标。
	Target string `json:"target"`
	// Output 是要输出的不可变版本及其读权。
	Output IMERef `json:"output"`
	// Last 是同一目标上次成功的签收号，无则为空。
	Last string `json:"last"`
	// Mode 为 first、unknown 或 checked，须逐次明示。
	Mode string `json:"mode"`
	// Baseline 只在已核实两份部署文件时指定对应回执。
	Baseline string `json:"baseline"`
}

func imeJobID(key string) string    { return "E" + checksum([]byte("local\x00ime-export\x00"+key)) }
func (q IMEExportQuery) id() string { return imeJobID(q.RequestKey) }
func imeJobName(s string) bool      { return len(s) == 65 && s[0] == 'E' && digestID.MatchString(s[1:]) }

func (q IMEExportQuery) valid() bool {
	return commandKey.MatchString(q.RequestKey) && digestID.MatchString(q.ExpectedIdentity) && digestID.MatchString(q.Target) &&
		q.Output.Version > 0 && q.Output.Version <= q.Revision && grantName.MatchString(q.Output.Read) &&
		(q.Last == "" || imeJobName(q.Last)) && ((q.Mode == "first" || q.Mode == "unknown") && q.Baseline == "" || q.Mode == "checked" && imeJobName(q.Baseline))
}

// IMEExportPreview 只交付有权的输出和已确认口径下的差异。返回前仍须调用 ConfirmDelivery。
type IMEExportPreview struct {
	// ID 是确认后可供重查的签收号。预先分配号码不表示已签收。
	ID string `json:"id"`
	// Query 回显本次选择，便于丢弃旧页面的迟到结果。
	Query IMEExportQuery `json:"query"`
	// Ticket 仅在当前进程有效，不能用作读取许可。
	Ticket string `json:"ticket"`
	// LastVersion 是上次导出的输出版本，零表示没有成功记录。
	LastVersion uint64 `json:"lastVersion"`
	// BaselineVersion 只对应用户手动核对过的回执。
	BaselineVersion uint64 `json:"baselineVersion"`
	// Result 含本次完整两表和所有需确认的冲突。
	ime.Result
	// Changes 仅在 checked 时有值。首次和未知都不能据此推断移除数量。
	Changes *ime.Difference `json:"changes,omitzero"`
}

// IMEExportCommand 是用户核对两表后的单次导出决定。回执丢失时按原命令查询。
type IMEExportCommand struct {
	// IMEExportQuery 不允许提交时更换目标、版本、比较依据或策略修订。
	IMEExportQuery
	// Ticket 来自完全相同的一次预览。
	Ticket string `json:"ticket"`
	// Keep 仅在存在重码等提示时明确同意保留。
	Keep bool `json:"keep"`
}

// IMEExportJob 仅为已配对用户标明版本与执行结果，不能当作读权或部署记录。
type IMEExportJob struct {
	// ID 是签收号，也是本次成品目录名。
	ID string `json:"id"`
	// Target 只用于核对当前挂载，不含路径。
	Target string `json:"target"`
	// Version 是本次选择的保存版。
	Version uint64 `json:"version"`
	// State 依次为 queued、writing、staged、publishing、exported，也可能停止为 cancelled、expired 或 review。
	State string `json:"state"`
	// Revision 是任务状态修订，零表示原记录已经无法核实。
	Revision uint64 `json:"revision"`
	// Grant 只对本进程仍可取消的签收提供。
	Grant string `json:"grant,omitzero"`
	// Stopping 表示已申请取消，仍在核对是否发布。
	Stopping bool `json:"stopping,omitzero"`
	// Reason 是终止或待核对的固定原因码，不能携带路径、摘要或运行错误。
	Reason string `json:"reason,omitzero"`
	// Created 是原批准时间，UTC。
	Created time.Time `json:"created"`
	// Updated 是最近一次持久进度时间，UTC。
	Updated time.Time `json:"updated"`
}

// IMEExports 按授权顺序倒序列出签收。没有配置目标时也能核对原记录。
type IMEExports struct {
	// Head 是查询所据的策略修订。
	Head policy.Head `json:"head"`
	// Revision 是当前保存修订。
	Revision uint64 `json:"revision"`
	// Target 仅含选择号和末级目录名。
	Target Directory `json:"target"`
	// Latest 是此目标最近一次成功回执，不能自动填为部署基准。
	Latest string `json:"latest"`
	// Blocked 非空表示本次目标不可用，只能按提示核对或另选。
	Blocked string `json:"blocked"`
	// Needed 标明上次导出缺少哪一版的读权。
	Needed uint64 `json:"needed,omitzero"`
	// Jobs 不交付原命令、版本正文和文件摘要。
	Jobs []IMEExportJob `json:"jobs"`
}

// 目标选择号不能替代核查。展示和所有写入入口都从同一份历史按实际身份查找。
func (a *App) imeDestination() (*local.IMETarget, Directory) {
	t, err := a.data.IMEDestination()
	if err != nil || !directoryName(t.Name()) {
		a.imeSecret = ""
		return nil, Directory{}
	}
	return t, Directory{ID: t.Site().ID(), Name: t.Name()}
}

// ListIMEExports 返回当前导出清单。核实到原件有变时仅给原任务补记暂停，不改导出目标。
// 调用方交付前仍须 ConfirmDelivery。
func (a *App) ListIMEExports(ctx context.Context) (IMEExports, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.listIMEExports(ctx)
}

func (a *App) listIMEExports(ctx context.Context) (IMEExports, error) {
	b, h, err := a.imeLedger(ctx)
	if err != nil {
		return IMEExports{}, err
	}
	defer b.proof.close()
	t, d := a.imeDestination()
	panel := IMEExports{Head: b.status.Head, Revision: b.revision(), Target: d}
	point := h.at(d.ID, "")
	panel.Latest = point.latest()
	switch {
	case t == nil:
		panel.Blocked = "unavailable"
	case point.last != nil && point.last.record.Reason == "changed":
		panel.Blocked = "changed"
	case point.review || (point.pending && a.imeActive.id == ""):
		panel.Blocked = "review"
	case point.pending:
		panel.Blocked = "pending"
	case t.Check(point.space) != nil:
		panel.Blocked = "changed"
	case point.last != nil:
		version := point.last.approval.Version
		if b.ref(version).Read == "" {
			panel.Blocked = "denied"
			panel.Needed = version
		} else if _, err := a.openIME(ctx, b, b.ref(version)); err != nil {
			if !imeSourceRestricted(err) {
				return IMEExports{}, err
			}
			panel.Blocked, panel.Needed = "denied", version
		} else if err := a.verifyReceipt(ctx, b, t, point.last); err != nil {
			if !errors.Is(err, ErrIMETarget) {
				return IMEExports{}, err
			}
			panel.Blocked = "changed"
		}
	}
	if panel.Blocked == "changed" {
		if err := a.holdIMEReceipt(point.last); err != nil {
			return IMEExports{}, err
		}
	}
	for _, task := range slices.Backward(h) {
		panel.Jobs = append(panel.Jobs, task.view(a.imeActive.id))
	}
	return panel, ctx.Err()
}

// 仅给本次实际核查的回执补记外改，保留原发布证明。重启和切换基准不能解除暂停。
func (a *App) holdIMEReceipt(t *imeTask) error {
	a.imeSecret = ""
	if t == nil || t.record.Reason == "changed" {
		return nil
	}
	held := t.record
	held.Reason = "changed"
	if err := a.saveIMETask(t, held); err != nil {
		a.imeHold = t.id()
		return err
	}
	return nil
}

// 新预览按该版本当前有效的读权查成品，不把外改内容当作新输入。短锁覆盖这次有上界的原件回读。
func (a *App) verifyReceipt(ctx context.Context, b imeBook, t *local.IMETarget, prior *imeTask) error {
	if prior == nil || prior.record.State != "exported" {
		return ErrIMETarget
	}
	n := prior.approval.Version
	e, err := b.entry(n)
	if err != nil {
		return err
	}
	unlock, err := a.policy.Acquire(ctx, policy.Access{Action: policy.Read, Source: "ime", Collection: "personal", Record: e.Record, Grant: b.ref(n).Read})
	if err != nil {
		return permissionError(err)
	}
	defer unlock()
	if err = t.VerifyIME(ctx, prior.record.Stamp); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrIMETarget
	}
	return nil
}

// 使用进程内随机密钥绑定每个确认参数。交付前可重算，页面看不到可猜测正文的文件指纹。
// 多页可分别核对，一旦签收即推进策略修订。重启或发现目标外改均不能沿用旧确认。
func (a *App) imeTicket(order imeOrder) string {
	if a.imeSecret == "" {
		a.imeSecret = rand.Text()
		a.imeTargetID = order.Command.Target
	}
	order.Command.Ticket = ""
	raw, err := json.Marshal(order)
	if err != nil {
		return ""
	}
	tag := hmac.New(sha256.New, []byte(a.imeSecret))
	_, _ = tag.Write(raw)
	return hex.EncodeToString(tag.Sum(nil))
}

// PreviewIMEExport 按权核对目标、原回执与完整输出，不创建目录或发放导出许可。
// 发现已有成品外改时给原任务补记暂停，清除旧确认。
func (a *App) PreviewIMEExport(ctx context.Context, q IMEExportQuery) (IMEExportPreview, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	proof := newIMEProof()
	defer proof.close()
	plan, err := a.imePlan(ctx, q, proof)
	if err != nil {
		return IMEExportPreview{}, err
	}
	return plan.preview(), nil
}

type imePlan struct {
	target  *local.IMETarget
	space   local.IMESpace
	order   imeOrder
	output  ime.Result
	changes *ime.Difference
}

func (p imePlan) preview() IMEExportPreview {
	return IMEExportPreview{ID: p.order.Command.id(), Query: p.order.Command.IMEExportQuery, Ticket: p.order.Command.Ticket, LastVersion: p.order.Last.Version, BaselineVersion: p.order.Baseline.Version, Result: p.output, Changes: p.changes}
}

func (a *App) imePlan(ctx context.Context, q IMEExportQuery, proof *imeProof) (imePlan, error) {
	if !q.valid() {
		return imePlan{}, ErrInvalid
	}
	b, h, err := a.imeLedger(ctx)
	if err != nil {
		return imePlan{}, err
	}
	b.proof = proof
	if q.ExpectedIdentity != b.status.Head.Identity || q.ExpectedRevision != b.status.Head.Revision || h.find(q.id()) != nil {
		return imePlan{}, ErrConflict
	}
	plan, err := a.planFor(ctx, b, h, q, nil)
	if err != nil {
		if errors.Is(err, ErrIMETarget) {
			a.imeSecret = ""
		}
		return imePlan{}, err
	}
	plan.order.Command.Ticket = a.imeTicket(plan.order)
	if plan.order.Command.Ticket == "" {
		return imePlan{}, ErrStorage
	}
	return plan, nil
}

// 重建的起点独立于输出版本。即使重建后又追加了修订，也不能借普通导出复用旧目标。
func (b imeBook) rebuildStart(version uint64) uint64 {
	for i := version; i > 0; i-- {
		if b.index.Entries[i-1].Command.Rebuild {
			return i
		}
	}
	return 0
}

// 预览、签收、暂存前和改名前都从当前历史推导原口径。已有暂存时，文件执行者按意图单独核对它。
func (a *App) planFor(ctx context.Context, b imeBook, h imeHistory, q IMEExportQuery, active *imeTask) (imePlan, error) {
	if !q.valid() || q.Revision != b.revision() {
		return imePlan{}, ErrConflict
	}
	target, d := a.imeDestination()
	if target == nil || d.ID != q.Target {
		return imePlan{}, ErrIMETarget
	}
	except := ""
	if active != nil {
		except = active.id()
	}
	point := h.at(d.ID, except)
	if point.pending || point.latest() != q.Last {
		return imePlan{}, ErrConflict
	}
	if point.review {
		return imePlan{}, ErrIMETarget
	}
	start := b.rebuildStart(q.Output.Version)
	if point.firstVersion != 0 && point.firstVersion < start {
		return imePlan{}, ErrIMEFresh
	}
	point.space.Fresh = start != 0 && point.firstVersion == 0
	if active == nil || active.record.Stamp == (local.IMEStamp{}) {
		if target.Check(point.space) != nil {
			if err := a.holdIMEReceipt(point.last); err != nil {
				return imePlan{}, err
			}
			return imePlan{}, ErrIMETarget
		}
	}
	// 只有指定目标的成功回执可以作为部署基准。首次和未知均不可复用前一次差异。
	link := func(id string) (imeLink, error) {
		if id == "" {
			return imeLink{}, nil
		}
		item := h.find(id)
		if item == nil || item.damaged || item.record.State != "exported" || item.record.Stamp.Target != d.ID {
			return imeLink{}, ErrIMETarget
		}
		ref := b.ref(item.approval.Version)
		if ref.Read == "" {
			return imeLink{}, ErrDenied
		}
		proof, err := item.record.proof()
		if err != nil {
			return imeLink{}, ErrStorage
		}
		if !slices.Contains(point.space.Required, item.record.Stamp) {
			point.space.Required = append(point.space.Required, item.record.Stamp)
		}
		return imeLink{Version: ref.Version, Read: ref.Read, Proof: proof}, nil
	}
	last, err := link(q.Last)
	if err != nil {
		return imePlan{}, err
	}
	base, err := link(q.Baseline)
	if err != nil {
		return imePlan{}, err
	}
	output, changes, err := a.imeImpact(ctx, b, imeSources{Output: q.Output, Last: last.ref(), Baseline: base.ref()})
	if err != nil {
		return imePlan{}, err
	}
	if output.Words+output.Phrases == 0 {
		// 两类都空只能预览已保存版本并引导手动撤下，不能为两份空表发放导出确认。
		return imePlan{}, ErrInvalid
	}
	for _, file := range point.space.Required {
		prior := h.find(file.Operation)
		if err := a.verifyReceipt(ctx, b, target, prior); err != nil {
			if errors.Is(err, ErrIMETarget) {
				// 确认时发现旧基准外改也须按目标暂停。改为未知或重启不能跳过这条记录。
				if saveErr := a.holdIMEReceipt(prior); saveErr != nil {
					return imePlan{}, saveErr
				}
			}
			return imePlan{}, err
		}
	}
	if err := a.confirmProof(ctx, b); err != nil {
		return imePlan{}, err
	}
	order := imeOrder{
		Command: IMEExportCommand{IMEExportQuery: q, Keep: output.NeedsKeep()},
		Last:    last, Baseline: base, Dictionary: checksum([]byte(output.Dictionary)), Table: checksum([]byte(output.Table)),
	}
	return imePlan{target: target, space: point.space, order: order, output: output.Result, changes: changes}, nil
}

// 只查已经签收的任务，不能凭孤立的许可补建签收记录。
func (a *App) priorIMEExport(h imeHistory, cmd IMEExportCommand) (IMEExportJob, error) {
	old := h.find(cmd.id())
	if old == nil {
		return IMEExportJob{}, nil
	}
	if old.damaged {
		return IMEExportJob{}, ErrIsolated
	}
	if old.record.Order.Command != cmd {
		return IMEExportJob{}, ErrConflict
	}
	return old.view(a.imeActive.id), nil
}

// SubmitIMEExport 先查同键旧回执。仅新命令可以凭原预览签收，离开页面不取消已经签收的任务。
func (a *App) SubmitIMEExport(ctx context.Context, cmd IMEExportCommand) (IMEExportJob, error) {
	if !cmd.valid() || !digestID.MatchString(cmd.Ticket) {
		return IMEExportJob{}, ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	b, h, err := a.imeLedger(ctx)
	if err != nil {
		return IMEExportJob{}, err
	}
	defer b.proof.close()
	if j, err := a.priorIMEExport(h, cmd); j.ID != "" || err != nil {
		return j, err
	}
	if a.imeActive.id != "" || b.status.Head.Identity != cmd.ExpectedIdentity || b.status.Head.Revision != cmd.ExpectedRevision {
		return IMEExportJob{}, ErrConflict
	}
	if a.backup != "" {
		return IMEExportJob{}, ErrBackingUp
	}
	plan, err := a.planFor(ctx, b, h, cmd.IMEExportQuery, nil)
	if err != nil {
		// 读来源期间另一页可能完成了签收。只能重读原任务，不能重做计划或授权。
		if b.proof.stale {
			_, current, check := a.readIMELedger(ctx)
			if check != nil {
				return IMEExportJob{}, check
			}
			if j, check := a.priorIMEExport(current, cmd); j.ID != "" || check != nil {
				return j, check
			}
		}
		if errors.Is(err, ErrIMETarget) {
			a.imeSecret = ""
		}
		return IMEExportJob{}, err
	}
	if plan.order.Command.Keep != cmd.Keep || !hmac.Equal([]byte(a.imeTicket(plan.order)), []byte(cmd.Ticket)) {
		return IMEExportJob{}, ErrConflict
	}
	plan.order.Command = cmd
	approval, err := plan.order.approval(b, plan.target.Site())
	if err != nil {
		return IMEExportJob{}, err
	}
	receipt, fresh, err := a.policy.Decide(ctx, approval)
	if err != nil {
		return IMEExportJob{}, permissionError(err)
	}
	if !fresh {
		return IMEExportJob{}, ErrConflict
	}
	a.imeSecret = ""
	// 只有许可、尚无可靠签收时，不能按原键补建。历史仍保留目标限制。
	defer func() {
		if a.imeActive.id != cmd.id() {
			a.policy.EndIMEExport(receipt.ID)
		}
	}()
	status, err := a.policy.Status()
	if err != nil {
		return IMEExportJob{}, permissionError(err)
	}
	signed := status.IMEExports()
	if len(signed) == 0 || !signed[len(signed)-1].Matches(approval) {
		return IMEExportJob{}, ErrConflict
	}
	t := imeTask{approval: signed[len(signed)-1]}
	unlock, err := a.policy.AcquireIMEExport(ctx, receipt.ID, approval)
	if err != nil {
		return IMEExportJob{}, permissionError(err)
	}
	defer unlock()
	if !b.proof.valid() {
		return IMEExportJob{}, ErrConflict
	}
	if err = a.saveIMETask(&t, imeRecord{Schema: 1, Order: plan.order, Grant: receipt.ID, State: "queued"}); err != nil {
		return IMEExportJob{}, err
	}
	a.imeActive = imeSlot{id: t.id(), grant: t.approval.Grant}
	a.notifyWorker()
	return t.view(a.imeActive.id), nil
}
