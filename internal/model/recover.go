package model

import (
	"github.com/Yhltmxh/Zhinian/internal/local"
)

// Lookup 只按原任务、批准和结果键核账。没有登记时返回空状态，损坏或错配时拒绝。
func Lookup(d *local.Data, job, approval, result string) (Outcome, error) {
	return checkOutcome(d, job, approval, result, "", "")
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

// ClearResponse 在正式结果已落稳或暂存失权但无法判定发布时清除两代正文。
// 仅按原回执摘要核对，撤销读权后无需再取正文，不改变送达和用量。
func ClearResponse(d *local.Data, job, approval string, out Outcome) error {
	if out.State != received || out.answer == "" {
		return ErrConflict
	}
	_, err := checkOutcome(d, job, approval, out.Result, "release", out.answer)
	return err
}

func checkOutcome(d *local.Data, job, approval, result, action, detail string) (Outcome, error) {
	if !digestPattern.MatchString(job) || !digestPattern.MatchString(result) {
		return Outcome{}, ErrInvalid
	}
	lock := d.CommitLock()
	lock.Lock()
	defer lock.Unlock()
	id := attemptID(job)
	ids, err := d.SnapshotIDsWithPrefix("attempts", id)
	if err != nil || len(ids) > 1 || len(ids) == 1 && ids[0] != id {
		return Outcome{}, ErrStorage
	}
	if len(ids) == 0 {
		if action == "reject" || action == "release" || action == "discard" {
			return Outcome{}, ErrConflict
		}
		return Outcome{}, nil
	}
	a, err := readAttempt(d, id)
	if err != nil {
		return Outcome{}, err
	}
	if a.Intent.Job != job || a.Intent.Approval != approval || a.Intent.Result != result {
		return Outcome{}, ErrConflict
	}
	old := a.State
	var cleanupPending bool
	switch action {
	case "recover":
		// 临时件受损要独立报给清理循环，不能借它干预双槽已经证明的发送意图。
		cleanupPending = a.Intent.Mode == "isolated" && d.DiscardResponseWrites(id) != nil
		switch old {
		case prepared:
			a.State = notSent
		case sending:
			a.State = unknown
		}
	case "release", "discard":
		if !a.Intent.Loopback || a.State != received || a.Answer != detail {
			return Outcome{}, ErrConflict
		}
		if action == "discard" {
			if a.Intent.Mode != "isolated" || a.Intent.Step != "chat.ask" && a.Intent.Step != "dictionary.intent" || a.Removal != "" && a.Reason != "unavailable" {
				return Outcome{}, ErrConflict
			}
			a.Reason = "unavailable"
		}
	case "reject":
		if old != received && old != invalid || old == received && a.Removal != "" {
			return Outcome{}, ErrConflict
		}
		if detail != "" {
			if a.Intent.Mode != "isolated" || a.Intent.Step != "dictionary.suggest" || old == invalid && a.Reason != detail {
				return Outcome{}, ErrConflict
			}
			a.Reason = detail
		}
		a.State, a.Answer = invalid, ""
	}
	if old != a.State && !transition(old, a.State) {
		return Outcome{}, ErrConflict
	}
	// 快照保留相邻两代。撤下正文后再提交一代，若中途停机，恢复只需补写无正文的代次。
	if a.Response != "" && (action == "release" || action == "reject" || action == "discard") {
		a.Response, a.Removal = "", "clearing"
		a, err = writeAttempt(d, a)
		if err != nil {
			return Outcome{}, err
		}
		old = a.State
	}
	if a.Removal == "clearing" && action != "" {
		a.Removal = "cleared"
		a, err = writeAttempt(d, a)
		if err != nil {
			return Outcome{}, err
		}
	}
	if old != a.State {
		if _, err := writeAttempt(d, a); err != nil {
			return Outcome{}, err
		}
	}
	out := a.outcome()
	out.CleanupPending = cleanupPending
	return out, nil
}
