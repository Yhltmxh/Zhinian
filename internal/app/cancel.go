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
	Item int `json:"item"`
	// All 仅在用户明确选择停止整批时为真。
	All bool `json:"all"`
}

// Cancel 持久化用户取消决定，不撤销已确认的逐项结果。
func (a *App) Cancel(ctx context.Context, id string, cmd CancelCommand) (Job, error) {
	if !commandKey.MatchString(cmd.RequestKey) || cmd.ExpectedRevision == 0 || cmd.Item < 0 || cmd.All != (cmd.Item == 0) {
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
	for _, decision := range r.Cancellations {
		if cmd.RequestKey == decision.RequestKey {
			if cmd != decision {
				return Job{}, ErrConflict
			}
			return j, nil
		}
	}
	if cmd.Item > len(r.Items) {
		return Job{}, ErrInvalid
	}
	if j.Revision != cmd.ExpectedRevision || (r.State != "queued" && r.State != "running") || (!cmd.All && r.Items[cmd.Item-1].Outcome != "pending") {
		return Job{}, ErrConflict
	}
	r.Cancellations = append(r.Cancellations, cmd)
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

// 逐条取消必须能解释所有跳过项。整批停止必须是最后一个决定，并至少停止一项。
func (r jobRecord) validCancellations() bool {
	skipped := 0
	for _, i := range r.Items {
		if i.Outcome == "skipped" {
			skipped++
		}
	}
	var prior uint64
	keys := map[string]bool{}
	targets := map[int]bool{}
	for i, c := range r.Cancellations {
		if !commandKey.MatchString(c.RequestKey) || keys[c.RequestKey] || c.ExpectedRevision <= prior {
			return false
		}
		prior = c.ExpectedRevision
		keys[c.RequestKey] = true
		if c.All {
			return c.Item == 0 && i == len(r.Cancellations)-1 && skipped > len(targets) && r.State == "cancelled"
		}
		if c.Item < 1 || c.Item > len(r.Items) || targets[c.Item] || r.Items[c.Item-1].Outcome != "skipped" {
			return false
		}
		targets[c.Item] = true
	}
	return len(targets) == skipped
}
