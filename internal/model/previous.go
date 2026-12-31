package model

import (
	"context"
	"slices"
	"strings"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

// Reuse 指出并发登记时找到的完整回执，须到原任务在本地验权、续验。
type Reuse struct {
	// Job 是原签收号，不能据此取得内容。
	Job string
}

// Error 不在提示中暴露任务号或正文。
func (e *Reuse) Error() string { return "已有完整回执，请核对原任务" }

// Previous 是一次本机盘点。不能代替模型入口登记时的复核。
type Previous struct {
	// Job 指向同结果键的完整回答，未完成业务校验时也要先查回。
	Job string
	// Pending 表示证据重叠，暂停新派发。与可读的已有结果分别判断。
	Pending bool
	// Retry 非空时须提示可能重复调用，并将核对过的这组失败证据交给用户另批。
	Retry string
}

// Previous 用本次已固定的原件和选项查重，不登记和发送。
func (q Request) Previous(ctx context.Context, d *local.Data) (Previous, error) {
	plan, body, err := q.freeze()
	if err != nil {
		return Previous{}, err
	}
	result, err := resultKey(plan, q.Recipient.Profile, body)
	if err != nil {
		return Previous{}, err
	}
	lock := d.CommitLock()
	lock.Lock()
	defer lock.Unlock()
	_, prev, err := scan(ctx, d, intent{Result: result, Step: q.Template.Step, Evidence: plan.Evidence()})
	return prev, err
}

func (a attempt) failed() bool {
	return a.State == limited || a.State == rejected || a.State == invalid
}

// 调用方持提交锁。签收回执按原任务核对，失败依据按稳定顺序累计，不能靠挑选旧记录另发。
func scan(ctx context.Context, d *local.Data, c intent) (attempt, Previous, error) {
	ids, err := d.SnapshotIDs("attempts")
	if err != nil {
		return attempt{}, Previous{}, ErrStorage
	}
	slices.Sort(ids)
	var prior attempt
	var prev Previous
	var failures strings.Builder
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return attempt{}, Previous{}, err
		}
		a, err := readAttempt(d, id)
		if err != nil {
			return attempt{}, Previous{}, err
		}
		switch {
		case a.Intent.Job == c.Job:
			if !c.same(a.Intent) {
				return attempt{}, Previous{}, ErrConflict
			}
			prior = a
		case a.Intent.Approval == c.Approval:
			return attempt{}, Previous{}, ErrConflict
		case a.State == received && a.Intent.Result == c.Result:
			prev.Job = a.Intent.Job
		case c.overlaps(a.Intent):
			if a.State == prepared || a.State == sending || a.State == unknown {
				prev.Pending = true
			}
			if a.failed() {
				failures.WriteString(a.ID)
				failures.WriteString(a.Failure)
			}
		}
	}
	if failures.Len() > 0 {
		prev.Retry = hashBytes([]byte(failures.String()))
	}
	return prior, prev, ctx.Err()
}
