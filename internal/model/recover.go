package model

import (
	"github.com/Yhltmxh/Zhinian/internal/local"
)

// Lookup 只按原任务、批准和结果键核账。没有登记时返回空状态，损坏或错配时拒绝。
func Lookup(d *local.Data, job, approval, result string) (Outcome, error) {
	return checkOutcome(d, job, approval, result, "")
}

// Recover 仅供唯一后台在原调用已经退出后使用。已存发送意图按送达不明处理，
// 只登记未发送意图的尝试才可证实未发。已有回答只在本地继续校验。
func Recover(d *local.Data, job, approval, result string) (Outcome, error) {
	return checkOutcome(d, job, approval, result, "recover")
}

// Reject 在业务校验失败时废弃本次固定回答的引用。保留送达和用量，不批准重试。
func Reject(d *local.Data, job, approval, result string) error {
	_, err := checkOutcome(d, job, approval, result, "reject")
	return err
}

func checkOutcome(d *local.Data, job, approval, result, action string) (Outcome, error) {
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
		if action == "reject" {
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
	switch action {
	case "recover":
		switch old {
		case prepared:
			a.State = notSent
		case sending:
			a.State = unknown
		}
	case "reject":
		if old != received && old != invalid {
			return Outcome{}, ErrConflict
		}
		a.State, a.Answer = invalid, ""
	}
	if old != a.State {
		if !transition(old, a.State) {
			return Outcome{}, ErrConflict
		}
		if _, err := writeAttempt(d, a); err != nil {
			return Outcome{}, err
		}
	}
	return a.outcome(), nil
}
