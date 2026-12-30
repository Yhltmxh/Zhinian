package app

import (
	"context"
	"slices"
)

func needsReceipts(kind, state string, items []Item) bool {
	return kind == "import" && (state == "completed" || state == "cancelled") &&
		slices.Contains(items, Item{Outcome: "failed", Reason: "storage"})
}

// 校验历史时只修改副本。一个已归档项最多对应一次补记，跳过、复用或未结束的项都不能更正。
func (r *jobRecord) undoCorrections() bool {
	if r.Kind != "import" || r.State != "completed" && r.State != "cancelled" || len(r.Corrections) > len(r.Items) {
		return false
	}
	r.Items = slices.Clone(r.Items)
	for _, number := range r.Corrections {
		if number < 1 || number > len(r.Items) || r.Items[number-1] != (Item{Outcome: "done"}) {
			return false
		}
		r.Items[number-1] = Item{Outcome: "failed", Reason: "storage"}
	}
	return true
}

// 已结束的任务只按原决定查回执，不重新派发。逐项让出提交锁，停服与备份不必等完整批次。
func (a *App) reconcileReceipts(ctx context.Context, id string, previous jobRecord) error {
	for i, item := range previous.Items {
		if item != (Item{Outcome: "failed", Reason: "storage"}) {
			continue
		}
		if err := a.reconcileReceipt(ctx, id, previous.Hash, i); err != nil {
			return err
		}
	}
	// 列表查到运行中、实际领取时可能已取消，须按实际核对的任务登记。期间若收到备份
	// 请求，部分项可能已让出安全点。备份由本循环执行，下一轮仍能接着查。
	a.mu.Lock()
	a.checkedReceipts[id] = a.backup == ""
	a.mu.Unlock()
	return nil
}

func (a *App) reconcileReceipt(ctx context.Context, id, hash string, index int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped || ctx.Err() != nil || a.backup != "" {
		return nil
	}
	r, j, err := a.load(id)
	if err != nil {
		return err
	}
	if r.Hash != hash || r.State != "completed" && r.State != "cancelled" ||
		index >= len(r.Items) || r.Items[index] != (Item{Outcome: "failed", Reason: "storage"}) {
		return ErrIsolated
	}
	b, err := r.batch()
	if err != nil || r.Material[index] == nil {
		return ErrIsolated
	}
	// 撤权不撤销已发生的交接。没有同一决定、版本和文件回执的完整证据就保留原记录，
	// 不能尝试保存，也不能用另一批成功的同一会话替代。
	done, err := a.confirmImport(ctx, r.saveRequest(b, index))
	if err != nil || !done {
		return nil
	}
	r.Items[index] = Item{Outcome: "done"}
	r.Corrections = append(r.Corrections, index+1)
	_, err = a.save(r, j.Revision)
	return err
}
