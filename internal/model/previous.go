package model

import (
	"context"
	"net/url"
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
	// Retry 非空时须提示可能重复调用，并将失败或无法取回的证据交给用户另批。
	Retry string
	limit string
	// 同组限流刚由另一项解除时，已批准过该组限制的并发请求仍可继续。
	resolvedRetry string
}

// freeze 已验证接收方是 HTTPS 端点。不同模型、账号别名或路径不能绕过同主机的服务暂停。
func (r Recipient) service() string {
	u, err := url.Parse(r.Profile.Endpoint)
	if err != nil {
		return ""
	}
	// 本机接收端的限流和解除不能改变平台状态。正式请求仍按全平台拦截，不因账号变化而失效。
	if r.Mode == "live" {
		return hashBytes([]byte("live\x00" + strings.ToLower(u.Hostname())))
	}
	return hashBytes([]byte(strings.ToLower(u.Hostname())))
}

// SameService 按派发时的限流范围比较两个已核准的接收方。缺失尝试时仍须核对原服务。
func (r Recipient) SameService(other Recipient) bool {
	return r.service() == other.service()
}

// Previous 用本次已固定的原件和选项查重，不登记和发送。
func (q Request) Previous(ctx context.Context, d *local.Data) (Previous, error) {
	plan, body, err := q.freeze()
	if err != nil {
		return Previous{}, err
	}
	result, err := q.resultKey(plan, body)
	if err != nil {
		return Previous{}, err
	}
	lock := d.CommitLock()
	lock.Lock()
	defer lock.Unlock()
	_, prev, err := q.scan(ctx, d, intent{Mode: q.Recipient.Mode, Result: result, Service: q.Recipient.service(), Step: plan.Step(), Evidence: plan.Evidence()})
	return prev, err
}

func (a attempt) failed() bool {
	// 已确认送达但在正式保存前被清除的回答不能复用。保留原送达状态，按失败证据另批。
	return a.State == limited || a.State == rejected || a.State == invalid || a.Reason == "unavailable"
}

// 调用方持提交锁。签收回执按原任务核对，风险依据按稳定顺序累计，不能靠挑选旧记录另发。
func (q Request) scan(ctx context.Context, d *local.Data, c intent) (attempt, Previous, error) {
	ids, err := d.SnapshotIDs("attempts")
	if err != nil {
		return attempt{}, Previous{}, ErrStorage
	}
	slices.Sort(ids)
	var prior attempt
	var prev Previous
	var failures, limits strings.Builder
	resumed := map[string]bool{}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return attempt{}, Previous{}, err
		}
		a, err := readAttempt(d, id)
		if err != nil {
			return attempt{}, Previous{}, err
		}
		if a.Intent.Service == c.Service {
			if a.State == limited {
				limits.WriteString(a.ID)
				limits.WriteString(a.Failure)
			}
			if a.State == received && a.Resumed != "" {
				resumed[a.Resumed] = true
			}
		}
		switch {
		case a.Intent.Job == c.Job:
			if !c.same(a.Intent) {
				return attempt{}, Previous{}, ErrConflict
			}
			prior = a
		case a.Intent.Approval == c.Approval:
			return attempt{}, Previous{}, ErrConflict
		case c.overlaps(a.Intent):
			if a.State == received && !a.failed() {
				// 送达有据不等于原回答仍可复用。即使已经清完两代，正式结果也可能刚被移走。
				// 绑定原尝试和回答摘要，不能用换钥、新会话或别的失败凭据绕过风险确认。
				if stagedMode(a.Intent.Mode) && (q.Available == nil || !q.Available(a.responseRef(), a.outcome())) {
					if a.Response != "" {
						// 许可已失效，清理还未结算。先暂停签收，待正式结果核清再决定是否另批。
						prev.Pending = true
					} else {
						failures.WriteString(a.ID)
						failures.WriteString(a.Answer)
					}
				} else if a.Intent.Result == c.Result {
					prev.Job = a.Intent.Job
				}
			}
			if a.State == prepared || a.State == sending || a.State == unknown {
				prev.Pending = true
			}
			if a.failed() {
				failures.WriteString(a.ID)
				failures.WriteString(a.Failure)
			}
		}
	}
	if limits.Len() > 0 {
		// 只解除用户核对过并已经恢复的那一组限流；新一次限流仍须再次确认。
		key := hashBytes([]byte(limits.String()))
		if !resumed[key] {
			prev.limit = key
			failures.WriteString(key)
		} else {
			prev.resolvedRetry = hashBytes([]byte(failures.String() + key))
		}
	}
	if failures.Len() > 0 {
		prev.Retry = hashBytes([]byte(failures.String()))
	}
	return prior, prev, ctx.Err()
}

// 登记与接管前共用。风险证据有变时须回到预览，不能借旧决定派发。
func (p Previous) check(retry string) error {
	if p.Job != "" {
		return &Reuse{Job: p.Job}
	}
	if p.Pending {
		return ErrPending
	}
	if p.Retry != retry && (p.resolvedRetry == "" || p.resolvedRetry != retry) {
		return ErrConflict
	}
	return nil
}
