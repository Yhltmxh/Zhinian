package app

import (
	"context"
	"errors"
	"slices"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// IMEExportCancel 只指向已签收的单次任务，不能据此撤销别的用途或重新执行。
type IMEExportCancel struct {
	// ID 是原签收号。
	ID string `json:"id"`
	// Grant 须是同一任务的导出许可。
	Grant string `json:"grant"`
}

// CancelIMEExport 排队时可直接取消。在途暂存先记下来，由执行者核实并收尾。
// 与发布争用同一把锁。发布在先时只返回已发生的事实，不删除任何成品。
func (a *App) CancelIMEExport(ctx context.Context, cmd IMEExportCancel) (IMEExportJob, error) {
	if !imeJobName(cmd.ID) || !grantName.MatchString(cmd.Grant) {
		return IMEExportJob{}, ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	_, h, err := a.imeLedger(ctx)
	if err != nil {
		return IMEExportJob{}, err
	}
	task := h.find(cmd.ID)
	if task == nil {
		return IMEExportJob{}, ErrNotFound
	}
	if task.damaged || cmd.Grant != task.approval.Grant {
		return IMEExportJob{}, ErrConflict
	}
	r := task.record
	if r.pending() && r.State != "publishing" && !r.Stop && a.imeActive.id == cmd.ID {
		r.Stop = true
		if r.State == "queued" {
			r.State = "cancelled"
		}
		if err := a.saveIMETask(task, r); err != nil {
			return IMEExportJob{}, err
		}
		if r.State == "cancelled" {
			a.endIME()
		} else if stop := a.imeActive.stop; stop != nil {
			// 先持久化取消，再打断本批写入。收尾不依赖已经取消的执行上下文。
			stop()
		}
	}
	return task.view(a.imeActive.id), nil
}

// 任务正文损坏也须能交还本次执行权。调用方在 a.mu 下整体设置和释放。
type imeSlot struct {
	id, grant string
	stop      context.CancelFunc
}

func (a *App) endIME() {
	if a.imeActive.id != "" {
		if a.imeActive.stop != nil {
			a.imeActive.stop()
		}
		a.policy.EndIMEExport(a.imeActive.grant)
		a.imeActive = imeSlot{}
	}
}

// 由现有唯一后台循环持有，离开页面不释放它。每次落盘前按签收号重取状态，不能盖过取消。
type imeWork struct {
	app  *App
	ctx  context.Context
	id   string
	plan imePlan
	done func()
}

// 当前进程只处理新签收。不确定的存储错误让本目标待核对，不阻塞其他任务。
func (a *App) runIMEExport(ctx context.Context) error {
	a.mu.Lock()
	id := a.imeActive.id
	stopped := a.stopped
	a.mu.Unlock()
	if stopped {
		return ErrStopped
	}
	if id == "" {
		return nil
	}
	defer func() {
		a.mu.Lock()
		if a.imeActive.id == id {
			a.endIME()
		}
		a.mu.Unlock()
	}()
	work, err := a.startIMEExport(ctx, id)
	if err == nil {
		defer work.done()
		err = work.stage()
		if err == nil {
			err = work.publish()
		}
	}
	if err == nil {
		return nil
	}
	return a.settleIME(ctx, id, err)
}

// 复核订单和冻结的批准。签收时的输出与读权必须逐项相同，不能按相同版本号换用新授权。
func (a *App) activeIMEPlan(ctx context.Context, id, state string, proof *imeProof) (imePlan, *imeTask, policy.LocalCommand, error) {
	var empty policy.LocalCommand
	b, h, err := a.imeLedger(ctx)
	if err != nil {
		return imePlan{}, nil, empty, err
	}
	task := h.find(id)
	if task == nil || task.damaged || a.imeActive.id != id || task.record.State != state {
		return imePlan{}, nil, empty, ErrConflict
	}
	r := task.record
	if r.Stop {
		return imePlan{}, nil, empty, context.Canceled
	}
	if task.approval.Revoked || b.status.Head.Revision != task.approval.Revision {
		return imePlan{}, nil, empty, ErrDenied
	}
	b.proof = proof
	plan, err := a.planFor(ctx, b, h, r.Order.Command.IMEExportQuery, task)
	if err != nil {
		return imePlan{}, nil, empty, err
	}
	plan.order.Command.Ticket = r.Order.Command.Ticket
	if plan.order != r.Order {
		return imePlan{}, nil, empty, ErrConflict
	}
	cmd, err := r.Order.approval(b, task.approval.Target)
	if err != nil {
		return imePlan{}, nil, empty, err
	}
	return plan, task, cmd, nil
}

func (a *App) startIMEExport(ctx context.Context, id string) (*imeWork, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	proof := newIMEProof()
	defer proof.close()
	plan, t, cmd, err := a.activeIMEPlan(ctx, id, "queued", proof)
	if err != nil {
		return nil, err
	}
	r := t.record
	work, done, err := a.policy.BeginIMEExport(ctx, r.Grant, cmd)
	if err != nil {
		return nil, permissionError(err)
	}
	r.State = "writing"
	if err := a.saveIMETask(t, r); err != nil {
		done()
		return nil, err
	}
	work, stop := context.WithCancel(work)
	a.imeActive.stop = stop
	return &imeWork{app: a, ctx: work, id: id, plan: plan, done: func() { stop(); done() }}, nil
}

// 仅在两份都核准后才发布暂存依据。文件写入和同步不占用任务锁。
func (w *imeWork) stage() error {
	a, p := w.app, w.plan
	stamp, err := p.target.StageIME(w.ctx, p.space, w.id, p.output.Dictionary, p.output.Table)
	if err != nil {
		return err
	}
	if !p.order.matches(stamp) {
		return ErrIsolated
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	// 撤权可能刚刚中断执行。仅补记本次已发生的暂存，不再读取词条。
	_, h, err := a.imeLedger(context.WithoutCancel(w.ctx))
	if err != nil {
		return err
	}
	task := h.find(w.id)
	if task == nil || task.damaged || a.imeActive.id != w.id || task.record.State != "writing" || task.record.Order != p.order {
		return ErrConflict
	}
	r := task.record
	r.State, r.Stamp = "staged", stamp
	return a.saveIMETask(task, r)
}

// 持有 a.mu 及策略短锁，必须在本次改名和回执交接后释放。锁内不等页面或重试文件操作。
type imeIntent struct {
	plan    imePlan
	task    *imeTask
	release func()
	// proof 把当前批准涉及的各版来源固定到真正发布。
	proof *imeProof
}

func (w *imeWork) intent() (*imeIntent, error) {
	a := w.app
	a.mu.Lock()
	// 这组原件一直持有到实际改名或放弃。前一轮暂存前的检查已失效。
	proof := newIMEProof()
	plan, t, cmd, err := a.activeIMEPlan(w.ctx, w.id, "staged", proof)
	if err != nil {
		proof.close()
		a.mu.Unlock()
		return nil, err
	}
	r := t.record
	unlock, err := a.policy.AcquireIMEExport(w.ctx, r.Grant, cmd)
	if err != nil {
		proof.close()
		a.mu.Unlock()
		return nil, permissionError(err)
	}
	release := func() { unlock(); proof.close(); a.mu.Unlock() }
	if !proof.valid() {
		release()
		return nil, ErrConflict
	}
	r.State = "publishing"
	if err := a.saveIMETask(t, r); err != nil {
		release()
		return nil, err
	}
	return &imeIntent{plan: plan, task: t, release: release, proof: proof}, nil
}

func (i *imeIntent) move(ctx context.Context) error {
	if !i.proof.valid() {
		return ErrConflict
	}
	return i.plan.target.PublishIME(ctx, i.plan.space, i.task.record.Stamp)
}

func (w *imeWork) publish() error {
	intent, err := w.intent()
	if err != nil {
		return err
	}
	defer intent.release()
	if err = intent.move(w.ctx); err != nil {
		return err
	}
	return w.app.recordIMEPublication(intent.task)
}

// 改名后操作系统也可能报告失败。核对原件和目标整体后才补回执，绝不再次调用 move。
func (a *App) settleIME(ctx context.Context, id string, cause error) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for {
		err := a.settleCurrentIME(ctx, id, cause)
		if err != errIMERecheck {
			return err
		}
	}
}

// 核对中另页取消或推进了任务。未写任何证据，释放本次原件后重新核实当前状态。
var errIMERecheck = errors.New("词表进度已更新")

func (a *App) settleCurrentIME(ctx context.Context, id string, cause error) error {
	b, h, err := a.imeLedger(ctx)
	if err != nil {
		return err
	}
	task := h.find(id)
	if task == nil || task.damaged {
		return ErrIsolated
	}
	r := task.record
	if !r.pending() {
		return nil
	}
	defer a.policy.EndIMEExport(r.Grant)
	finish := func(state, reason string) error {
		next := r
		next.State, next.Reason = state, reason
		if state == "expired" && r.Stop {
			next.State, next.Reason = "cancelled", ""
		}
		return a.saveIMETask(task, next)
	}
	// 已落稳的独立回执记载的是事实。即使后来撤销许可也不能把它改成失败。
	if task.received {
		return a.recordIMEPublication(task)
	}
	reason := "changed"
	if errors.Is(cause, ErrStopped) {
		reason = "interrupted"
	}
	if task.approval.Revoked || errors.Is(cause, ErrDenied) || errors.Is(cause, policy.ErrDenied) {
		reason = "withdrawn"
	}
	target, dir := a.imeDestination()
	if r.State == "queued" {
		// 未开工不查词条。重启恰好选择了原目标时也核对抢建，不访问其他目标。
		if errors.Is(cause, ErrIMETarget) || (target != nil && dir.ID == r.Order.Command.Target && target.Check(h.at(dir.ID, id).space) != nil) {
			return finish("review", "changed")
		}
		return finish("expired", reason)
	}
	if target == nil || dir.ID != r.Order.Command.Target {
		return ErrIMETarget
	}
	point := h.at(dir.ID, id)
	if point.review || point.pending || point.latest() != r.Order.Command.Last {
		return finish("review", "uncertain")
	}
	if r.State == "writing" {
		// 没有两份完整原件的依据。仅在现场没有遗留或意外内容时可判定本次未发布。
		if target.Check(point.space) != nil {
			return finish("review", "uncertain")
		}
		if r.Order.Command.Last == "" {
			return finish("expired", reason)
		}
	}
	cmd, err := r.Order.approval(b, task.approval.Target)
	if err != nil {
		return err
	}
	// 已有发布回执在上方直接核账。还要核文件或清理暂存时，另在本次恢复中核验所有来源。
	defer b.proof.close()
	_, _, err = a.imeImpact(ctx, b, imeSources{Output: r.Order.Command.Output, Last: r.Order.Last.ref(), Baseline: r.Order.Baseline.ref()})
	if err != nil {
		// 不能以旧修订登记暂停证据，尤其不能把刚刚收到的取消误判成撤权。
		if b.proof.stale {
			return errIMERecheck
		}
		if imeSourceRestricted(err) {
			return finish("review", "withdrawn")
		}
		return err
	}
	unlock, err := a.policy.AcquireIMEReview(ctx, r.Grant, cmd)
	if err != nil {
		if errors.Is(err, policy.ErrDenied) {
			return finish("review", "withdrawn")
		}
		return permissionError(err)
	}
	defer unlock()
	// 等待核账锁期间原件仍可能变化，失去依据时保留现场。下方耗时核对目标后再复查。
	if !b.proof.valid() {
		return finish("review", "changed")
	}
	// 即使成品尚未出现，遇到已有文件外改也应保留双方，不能清理本批原件。
	for id, link := range map[string]imeLink{r.Order.Command.Last: r.Order.Last, r.Order.Command.Baseline: r.Order.Baseline} {
		if id == "" {
			continue
		}
		old := h.find(id)
		if old == nil || old.damaged || old.record.State != "exported" || old.approval.Target.ID() != dir.ID || link.Version != old.approval.Version {
			return finish("review", "uncertain")
		}
		proof, err := old.record.proof()
		if err != nil || proof != link.Proof || target.VerifyIME(ctx, old.record.Stamp) != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return finish("review", "changed")
		}
	}
	if r.State == "writing" {
		return finish("expired", reason)
	}
	if r.State == "publishing" {
		withResult := point.space
		withResult.History = append(slices.Clone(withResult.History), target.Site())
		withResult.Outputs = append(slices.Clone(withResult.Outputs), r.Stamp.IMEFolder)
		if target.Check(withResult) == nil && target.VerifyIME(ctx, r.Stamp) == nil {
			if !b.proof.valid() {
				return finish("review", "changed")
			}
			return a.recordIMEPublication(task)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// 已记意图后，即便只见原暂存名，也不能排除成品已发布又被移回。保留现场。
		return finish("review", "uncertain")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !b.proof.valid() {
		return finish("review", "changed")
	}
	if target.DiscardIME(ctx, point.space, r.Stamp) == nil {
		return finish("expired", reason)
	}
	return finish("review", "uncertain")
}

// 启动时只核对原任务。新进程可能在循环启动前完成签收，不能将它当成中断任务。
// 只有已落稳的回执和从未开工的签收可脱离目标核实。其他目标的现场不碰。
// 任何未能持久推进的记录在查询中仍是待核对，不影响其余后台任务。
func (a *App) recoverIME(ctx context.Context) {
	a.mu.Lock()
	_, h, err := a.imeLedger(ctx)
	active := a.imeActive.id
	a.mu.Unlock()
	if err != nil {
		return
	}
	for i := range h {
		t := &h[i]
		if !t.damaged && t.record.pending() && t.id() != active {
			if ctx.Err() != nil {
				return
			}
			_ = a.settleIME(ctx, t.id(), ErrStopped)
		}
	}
}
