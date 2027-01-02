package app

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"
	"time"
)

// ErrStopped 表示此实例已停接任务，不可在原入口重复启动循环。
var ErrStopped = errors.New("后台正在停止，请重新启动后查看任务")

// Run 从进程上下文启动唯一执行循环，直到停服或无法可靠保存进度。
// 启动者须等它返回后再释放目录。页面连接不持有此上下文。
func (a *App) Run(ctx context.Context) error {
	a.mu.Lock()
	if a.stopped {
		a.mu.Unlock()
		return ErrStopped
	}
	if a.worker != nil {
		a.mu.Unlock()
		return errors.New("已有执行循环")
	}
	ctx, a.worker = context.WithCancel(ctx)
	a.mu.Unlock()
	defer a.Stop()
	defer a.watchResponses(ctx)()
	if err := a.recoverBackups(ctx); err != nil {
		a.holdBackups()
	}
	a.recoverIME(ctx)
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		// 只有本进程新签收的词表才可执行。进度无法核实会保留原记录待核对。
		if err := a.runIMEExport(ctx); err != nil && ctx.Err() != nil {
			return nil
		}
		// 单个模型任务损坏不阻塞已签收的其他业务。下轮只能按已落稳的证据恢复。
		if err := a.runChats(ctx); err != nil && ctx.Err() != nil {
			return nil
		}
		if err := a.runModels(ctx); err != nil && ctx.Err() != nil {
			return nil
		}
		if err := a.runBackup(ctx); err != nil {
			a.holdBackups()
		}
		list, err := a.Jobs()
		if err != nil {
			return err
		}
		// 列表按创建时间倒序展示，执行则从最早的未完成项开始。
		for _, job := range slices.Backward(list.Jobs) {
			// 暂停后直接取消也能产生新的终态。只在启动时扫描一次会漏掉它。
			if job.State != "queued" && job.State != "running" &&
				(a.checkedReceipts[job.ID] || !needsReceipts(job.Kind, job.State, job.Items)) {
				continue
			}
			if err := a.runJob(ctx, job.ID); err != nil {
				// 扫描后单个任务可能损坏或消失。不能用旧视图补建，也不能阻止无关任务。
				if errors.Is(err, ErrIsolated) || errors.Is(err, ErrNotFound) {
					continue
				}
				return err
			}
			if ctx.Err() != nil {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-a.wake:
		case <-tick.C:
		}
	}
	return nil
}

// Stop 先停接单再中断在途等待。归档与演示可在重启后续办，手动备份和词表导出只核对现场。可重复调用。
// 显式取消业务任务是独立操作。Stop 不等待，启动者仍须等待 Run 返回。
func (a *App) Stop() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stopLocked()
}

// RequestStop 接受对本实例的停服请求。调用者须把授权期限传入 ctx。
// 在途提交让出锁时若请求已失效就不再停服。成功只表示停止接单，退出仍由启动者等待。
func (a *App) RequestStop(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	a.stopLocked()
	return nil
}

func (a *App) stopLocked() {
	a.stopped = true
	for id := range a.maintenance {
		a.dismissMaintenance(id)
	}
	if a.scan != nil {
		a.scan()
	}
	if a.upload.cancel != nil {
		a.upload.cancel()
	}
	a.dropIME()
	a.endIME()
	a.imeSecret = ""
	for id := range a.previews {
		a.dropPreview(id)
	}
	if a.worker != nil {
		a.worker()
	}
}

func nextItem(items []Item) int {
	return slices.IndexFunc(items, func(i Item) bool { return i.Outcome == "pending" })
}

// 首次领取前先持久标记运行中，重启后沿用此前的逐项结果。
func (a *App) claim(ctx context.Context, id string) (jobRecord, <-chan struct{}, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	// 备份已签收时只让在途项落稳。下一轮先完成备份，再从任务真实进度重新领取。
	if a.stopped || ctx.Err() != nil || a.backup != "" {
		return jobRecord{}, nil, nil
	}
	r, j, err := a.load(id)
	if err != nil {
		return jobRecord{}, nil, err
	}
	if r.State == "queued" {
		r.State = "running"
		if _, err := a.save(r, j.Revision); err != nil {
			return jobRecord{}, nil, err
		}
	}
	// 在释放提交锁前登记等待，取消不会漏掉刚领取的这一项。
	if r.State == "running" {
		a.active = activeItem{id: id, number: nextItem(r.Items) + 1, interrupted: make(chan struct{})}
		return r, a.active.interrupted, nil
	}
	return r, nil, nil
}

// 只从已签收 ID 找输入，每一项都有独立的停服检查和持久进度。
func (a *App) runJob(ctx context.Context, id string) error {
	for ctx.Err() == nil {
		r, interrupted, err := a.claim(ctx, id)
		if err != nil {
			return err
		}
		if r.State != "running" {
			if !a.checkedReceipts[id] && needsReceipts(r.Kind, r.State, r.Items) {
				return a.reconcileReceipts(ctx, id, r)
			}
			return nil
		}
		index := nextItem(r.Items)
		if index < 0 {
			return ErrIsolated
		}
		// 放慢只用于合成演示，等待和解析都不能占住提交锁。
		if r.Slow {
			select {
			case <-ctx.Done():
				return nil
			case <-interrupted:
				continue
			case <-time.After(3 * time.Second):
			}
		}
		var outcome Item
		if r.Kind == "demo" {
			outcome = inspectItem(r, index)
		}
		if err := a.complete(ctx, id, r.Hash, index, outcome); err != nil {
			return err
		}
	}
	return nil
}

// complete 与停服、取消共用短锁。归档先复查任务，再提交单项和进度，中间不接受取消。
func (a *App) complete(ctx context.Context, id, hash string, index int, item Item) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped || ctx.Err() != nil {
		return nil
	}
	r, j, err := a.load(id)
	if err != nil {
		return err
	}
	// 只把结果提交给领取时的同一输入和待处理项。停服后仍是未完成项，重启再处理。
	if r.Hash != hash || index < 0 || index >= len(r.Items) {
		return ErrIsolated
	}
	if r.Items[index].Outcome == "skipped" {
		// 取消先于结果落盘，丢弃迟到的纯本地预检，不影响下一项。
		return nil
	}
	if r.State != "running" || nextItem(r.Items) != index {
		return ErrIsolated
	}
	if r.Kind == "import" {
		item, err = a.archiveItem(ctx, r, index)
		if errors.Is(err, errPolicyUnavailable) {
			r.State = "paused"
			r.Holds = append(r.Holds, hold{Before: j.Revision, Reason: "policy"})
			_, err = a.save(r, j.Revision)
			return err
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
	}
	r.record(index, item)
	_, err = a.save(r, j.Revision)
	return err
}

func (r *jobRecord) record(index int, item Item) {
	r.Items[index] = item
	if nextItem(r.Items) < 0 {
		r.State = "completed"
	}
}

// 三条固定样本只携带前面已通过的项参与判重，和页面的内存预检共享同一规则。
func inspectItem(r jobRecord, index int) Item {
	var raw []jsontext.Value
	if json.Unmarshal(r.Input, &raw) != nil || index >= len(raw) {
		return Item{Outcome: "failed", Reason: "invalid"}
	}
	var batch []jsontext.Value
	for i := 0; i < index; i++ {
		if r.Items[i].Outcome == "done" {
			batch = append(batch, raw[i])
		}
	}
	b, err := json.Marshal(append(batch, raw[index]))
	if err != nil {
		return Item{Outcome: "failed", Reason: "invalid"}
	}
	result, err := InspectDemo(b)
	if err != nil || result.Invalid > 0 {
		return Item{Outcome: "failed", Reason: "invalid"}
	}
	if result.Duplicates > 0 {
		return Item{Outcome: "reused", Reason: "duplicate"}
	}
	return Item{Outcome: "done"}
}
