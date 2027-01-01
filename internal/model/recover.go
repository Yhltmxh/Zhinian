package model

import (
	"github.com/Yhltmxh/Zhinian/internal/local"
)

// Lookup 只按原任务、批准和结果键核账。没有登记时返回空状态，损坏或错配时拒绝。
func Lookup(d *local.Data, job, approval, result string) (Outcome, error) {
	return checkOutcome(d, job, approval, result, "", "")
}

// ConfirmAnswerLocked 仅供持有提交锁的调用者查验上文。核对原尝试、批准、结果键和
// 已保存的回答摘要，不领取正文，不推进恢复，也不重复获取同一把锁。
func ConfirmAnswerLocked(d *local.Data, job, approval, result, answer string) bool {
	out, err := checkOutcomeLocked(d, ResponseRef{Job: job, Approval: approval, Result: result}, "", "")
	return err == nil && answer != "" && out.AnswerDigest() == answer
}

// Recover 仅供唯一后台在原调用已经退出后使用。已存发送意图按送达不明处理，
// 只登记未发送意图的尝试才可证实未发。已有回答只在本地继续校验。
func Recover(d *local.Data, job, approval, result string) (Outcome, error) {
	return checkOutcome(d, job, approval, result, "recover", "")
}

// Reject 在业务校验失败时废弃本次回答和暂存。保留送达和用量，不批准重试。
func Reject(d *local.Data, job, approval, result string) error {
	_, err := checkOutcome(d, job, approval, result, "reject", "")
	return err
}

// DiscardWords 在用户拒存、暂存许可失效或选材已变化时废弃未保存的词条回答。
// 送达和用量继续可查，新预览必须提示重复请求风险。正式结果不能走此入口。
func DiscardWords(d *local.Data, job, approval, result, reason string) error {
	if reason != "declined" && reason != "stage" && reason != "source" {
		return ErrInvalid
	}
	_, err := checkOutcome(d, job, approval, result, "reject", reason)
	return err
}

// DiscardChat 仅用于会话所有者已确认没有正式结果的回答。送达与用量不变，
// 第一代撤下正文时就记入无法取回的证据，后续同一问题必须提示重复调用风险。
func DiscardChat(d *local.Data, job, approval string, out Outcome) error {
	if out.State != received || out.answer == "" {
		return ErrConflict
	}
	_, err := checkOutcome(d, job, approval, out.Result, "discard", out.answer)
	return err
}

// WithdrawUnverified 在原任务已确认取消或本机许可失效、正式结果却无法核对时撤下暂存。
// 不推断是否已发布，保留原回执和待核标记，由结果所有者复查后结算。
func WithdrawUnverified(d *local.Data, job, approval string, out Outcome) error {
	if out.State != received || !out.Staged || out.answer == "" {
		return ErrConflict
	}
	_, err := checkOutcome(d, job, approval, out.Result, "defer", out.answer)
	return err
}

// ClearResponse 在正式结果已落稳后清除两代正文。
// 仅按原回执摘要核对，撤销读权后无需再取正文，不改变送达和用量。
func ClearResponse(d *local.Data, job, approval string, out Outcome) error {
	if out.State != received || out.answer == "" {
		return ErrConflict
	}
	_, err := checkOutcome(d, job, approval, out.Result, "release", out.answer)
	return err
}

func checkOutcome(d *local.Data, job, approval, result, action, detail string) (Outcome, error) {
	lock := d.CommitLock()
	lock.Lock()
	defer lock.Unlock()
	return checkOutcomeLocked(d, ResponseRef{Job: job, Approval: approval, Result: result}, action, detail)
}

// 调用方持提交锁。每次重新打开原尝试，清理时不能沿用枚举时读到的旧状态。
func checkOutcomeLocked(d *local.Data, ref ResponseRef, action, detail string) (Outcome, error) {
	if !digestPattern.MatchString(ref.Job) || !digestPattern.MatchString(ref.Result) {
		return Outcome{}, ErrInvalid
	}
	id := attemptID(ref.Job)
	// 已失权或已开始清理的原件按精确尝试号与双槽核验。异常同名前缀不应延长保留期限。
	// 所有核账、重开与业务决定仍严格检查整个前缀，绝不据不完整清单推断未发。
	if action != "clean" && action != "withdraw" {
		ids, err := d.SnapshotIDsWithPrefix("attempts", id)
		if err != nil || len(ids) > 1 || len(ids) == 1 && ids[0] != id {
			return Outcome{}, ErrStorage
		}
		if len(ids) == 0 {
			if action == "reject" || action == "release" || action == "discard" || action == "defer" {
				return Outcome{}, ErrConflict
			}
			return Outcome{}, nil
		}
	}
	a, err := readAttempt(d, id)
	if err != nil {
		return Outcome{}, err
	}
	if a.Intent.Job != ref.Job || a.Intent.Approval != ref.Approval || a.Intent.Result != ref.Result {
		return Outcome{}, ErrConflict
	}
	old, deferred := a.State, a.NeedsCheck
	var cleanupPending bool
	switch action {
	case "recover":
		// 临时件受损要独立报给清理循环，不能借它干预双槽已经证明的发送意图。
		cleanupPending = stagedMode(a.Intent.Mode) && d.DiscardResponseWrites(id) != nil
		switch old {
		case prepared:
			a.State = notSent
		case sending:
			a.State = unknown
		}
	case "withdraw":
		if !stagedMode(a.Intent.Mode) || a.Intent.Mode != ref.Mode || a.State != received || a.Answer != ref.answer || a.Intent.Scope != ref.scope || a.Intent.Step != ref.Step {
			return Outcome{}, ErrConflict
		}
		if a.Response != "" {
			a.NeedsCheck = true
		}
	case "defer":
		if !stagedMode(a.Intent.Mode) || a.State != received || a.Answer != detail || a.Response == "" {
			return Outcome{}, ErrConflict
		}
		a.NeedsCheck = true
	case "release", "discard":
		if !a.Intent.storesResponse() || a.State != received || a.Answer != detail {
			return Outcome{}, ErrConflict
		}
		if action == "discard" {
			if !stagedMode(a.Intent.Mode) || a.Intent.Step != "chat.ask" && a.Intent.Step != "dictionary.intent" || a.Removal != "" && !deferred && a.Reason != "unavailable" {
				return Outcome{}, ErrConflict
			}
			a.Reason = "unavailable"
		}
		a.NeedsCheck = false
	case "reject":
		if old != received && old != invalid || old == received && a.Removal != "" && !(deferred && detail == "stage") {
			return Outcome{}, ErrConflict
		}
		if detail != "" {
			if !stagedMode(a.Intent.Mode) || a.Intent.Step != "dictionary.suggest" || old == invalid && a.Reason != detail {
				return Outcome{}, ErrConflict
			}
			a.Reason = detail
		}
		a.State, a.Answer, a.NeedsCheck = invalid, "", false
	}
	if old != a.State && !transition(old, a.State) {
		return Outcome{}, ErrConflict
	}
	// 快照保留相邻两代。撤下正文后再提交一代，若中途停机，恢复只需补写无正文的代次。
	if a.Response != "" && (action == "release" || action == "reject" || action == "discard" || action == "withdraw" || action == "defer") {
		a.Response, a.Removal = "", "clearing"
		a, err = writeAttempt(d, a)
		if err != nil {
			return Outcome{}, err
		}
	}
	if a.Removal == "clearing" && action != "" {
		a.Removal = "cleared"
		a, err = writeAttempt(d, a)
		if err != nil {
			return Outcome{}, err
		}
		old, deferred = a.State, a.NeedsCheck
	}
	if old != a.State || deferred != a.NeedsCheck {
		if _, err := writeAttempt(d, a); err != nil {
			return Outcome{}, err
		}
	}
	out := a.outcome()
	out.CleanupPending = cleanupPending
	return out, nil
}
