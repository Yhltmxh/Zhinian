package app

import "context"

type activeItem struct {
	id          string
	number      int
	interrupted chan struct{}
}

// CancelCommand 指定一项或未完成的整批，必须明确选择其中之一。
type CancelCommand struct {
	// RequestKey 由本次决定生成，重交相同命令时沿用。
	RequestKey string `json:"requestKey"`
	// ExpectedRevision 是决定时看到的任务修订。
	ExpectedRevision uint64 `json:"expectedRevision"`
	// Item 从 1 开始，与签收清单顺序一致。整批停止时为 0。
	Item int `json:"item,omitzero"`
	// All 仅在用户明确选择停止整批时为真。
	All bool `json:"all,omitzero"`
}

// Cancel 持久化用户取消决定，不撤销已确认的逐项结果。
// 同一任务内同键同参返回当前进度，改参或新键引用旧修订时冲突。
// 停服拒绝接收决定。保存结果不明时先重查任务，再决定是否原键重交。
func (a *App) Cancel(ctx context.Context, id string, cmd CancelCommand) (Job, error) {
	if !cmd.valid() {
		return Job{}, ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return Job{}, ErrStopped
	}
	if err := ctx.Err(); err != nil {
		return Job{}, err
	}
	r, j, err := a.load(id)
	if err != nil {
		return Job{}, err
	}
	for _, h := range r.Holds {
		if h.Continue != nil && cmd.RequestKey == h.Continue.RequestKey {
			return Job{}, ErrConflict
		}
	}
	for _, decision := range r.Cancellations {
		if cmd.RequestKey == decision.RequestKey {
			if cmd != decision {
				return Job{}, ErrConflict
			}
			return j, nil
		}
	}
	if a.backup != "" {
		return Job{}, ErrBackingUp
	}
	if cmd.Item > len(r.Items) {
		return Job{}, ErrInvalid
	}
	// 单执行循环只有首个待办可能已交接。其他独立项仍可取消，
	// 不能因为前一项资料暂时不可核对就迫使用户继续保存本项。
	if cmd.All || cmd.Item == nextItem(r.Items)+1 {
		if err := a.recoverImport(ctx, r, j); err != nil {
			return Job{}, err
		}
	}
	if j.Revision != cmd.ExpectedRevision || !r.skip(cmd) {
		return Job{}, ErrConflict
	}
	r.Cancellations = append(r.Cancellations, cmd)
	if err := ctx.Err(); err != nil {
		return Job{}, err
	}
	saved, err := a.save(r, j.Revision)
	if err != nil {
		return Job{}, err
	}
	// 只有意图和跳过结果已经一起提交，才中断对应的本地等待。其他任务或其他项不受影响。
	if a.active.id == id && (cmd.All || a.active.number == cmd.Item) {
		close(a.active.interrupted)
		a.active = activeItem{}
	}
	return saved, nil
}

func (c CancelCommand) valid() bool {
	return commandKey.MatchString(c.RequestKey) && c.ExpectedRevision > 0 && c.Item >= 0 && c.All == (c.Item == 0)
}

// skip 只修改将要提交的副本。决定必须指向仍然待办的步骤。
func (r *jobRecord) skip(cmd CancelCommand) bool {
	if (r.State != "queued" && r.State != "running" && r.State != "paused") || (!cmd.All && (cmd.Item > len(r.Items) || r.Items[cmd.Item-1].Outcome != "pending")) {
		return false
	}
	skipped := 0
	for i, item := range r.Items {
		if item.Outcome == "pending" && (cmd.All || cmd.Item == i+1) {
			r.Items[i] = Item{Outcome: "skipped", Reason: "cancelled"}
		}
		if r.Items[i].Outcome == "skipped" {
			skipped++
		}
	}
	if cmd.All || skipped == len(r.Items) {
		r.State = "cancelled"
	} else if nextItem(r.Items) < 0 {
		r.State = "completed"
	}
	return true
}
