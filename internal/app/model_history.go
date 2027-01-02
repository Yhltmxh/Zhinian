package app

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"slices"

	"github.com/Yhltmxh/Zhinian/internal/model"
)

var errModelGap = errors.New("模型任务与尝试需要核对")

// 在任务锁内核对两份独立事实。仅枚举尝试无法发现整项目录消失。
// 未决任务或已完成的响应缺失时，换模型也不能把缺口解释成没有发送过。
func (a *App) modelHistory(ctx context.Context, records []modelRecord, evidence []string, recipient model.Recipient) (model.Report, error) {
	report, err := model.UsageReport(ctx, a.data)
	if err != nil {
		return model.Report{}, modelError(err)
	}
	attempts := make(map[string]model.TaskUsage, len(report.Tasks))
	for _, row := range report.Tasks {
		if _, exists := attempts[row.Job]; exists {
			return model.Report{}, ErrStorage
		}
		attempts[row.Job] = row
	}
	for _, r := range records {
		row := attempts[r.Job.ID]
		if row.Job != "" && !row.Belongs("dictionary.suggest", r.Job.Approval, r.Result, r.Recipient) {
			return model.Report{}, ErrStorage
		}
		state := row.State
		delete(attempts, r.Job.ID)
		matches := false
		switch r.Job.State {
		case "queued", "paused", "cancelled":
			matches = state == ""
		case "running":
			matches = state != "" || a.inFlight.approval == r.Job.Approval
		case "not_sent":
			matches = state == "" || state == "not_sent"
		case "waiting_review", "restricted":
			matches = state == "received"
		default:
			matches = state == r.Job.State
		}
		if matches {
			continue
		}
		// 限流覆盖整个服务。旧尝试缺失时，另一篇笔记也不能凭之前的批准继续发送。
		// nil 查全部笔记。会话显式指定空证据，只拒绝相同服务的已知限流。
		if evidence == nil || (r.Job.State == "limited" && recipient.SameService(r.Recipient)) ||
			slices.ContainsFunc(evidence, func(id string) bool { return slices.Contains(r.Evidence, id) }) {
			return model.Report{}, errModelGap
		}
	}
	// 一份回执只消耗一次，不能把无法归属的记录当成另一种用途的正常数据。
	chats, err := a.chatRecords(ctx, "")
	if err != nil {
		return model.Report{}, err
	}
	for _, r := range chats {
		row := attempts[r.Job.ID]
		if row.Job != "" && !row.Belongs(r.Step, r.Job.Approval, r.Result, r.Recipient) {
			return model.Report{}, ErrStorage
		}
		delete(attempts, r.Job.ID)
		if !a.chatMatches(r, row.State) {
			return model.Report{}, errModelGap
		}
	}
	if len(attempts) > 0 {
		return model.Report{}, ErrStorage
	}
	return report.ForMode(a.mode()), nil
}

func (a *App) checkModelHistory(ctx context.Context, evidence []string, recipient model.Recipient) error {
	records, err := a.modelRecords(ctx)
	if err != nil {
		return err
	}
	_, err = a.modelHistory(ctx, records, evidence, recipient)
	if errors.Is(err, errModelGap) {
		return ErrStorage
	}
	return err
}

// 一次新键命中旧任务时也要核账。单列回执避免修改正在运行的任务修订。
type modelReuse struct {
	// ID 是本次命令键在原策略身份下的定位号。
	ID string `json:"id"`
	// Command 固定全部提交参数的摘要。
	Command string `json:"command"`
	// Job 引用真正签收的唯一任务。
	Job string `json:"job"`
}

func (a *App) recordReuse(id, cmd string, job ModelJob) error {
	raw, err := json.Marshal(modelReuse{ID: id, Command: cmd, Job: job.ID})
	if err != nil {
		return ErrInvalid
	}
	if _, err = a.data.SaveSnapshot("model-reuse", id, 0, raw); err != nil {
		return ErrStorage
	}
	return nil
}

func (a *App) priorModel(id, cmd string) (ModelJob, error) {
	if prior, err := a.readModel(id); err == nil {
		if prior.Recipient.Mode != a.mode() || prior.Command != cmd {
			return ModelJob{}, ErrConflict
		}
		return prior.Job, nil
	} else if !errors.Is(err, ErrNotFound) {
		return ModelJob{}, err
	}
	s, err := a.data.ReadSnapshot("model-reuse", id)
	if errors.Is(err, os.ErrNotExist) {
		return ModelJob{}, ErrNotFound
	}
	var ref modelReuse
	if err != nil || s.Revision != 1 || json.Unmarshal(s.Body, &ref, json.RejectUnknownMembers(true)) != nil || ref.ID != id || ref.Job == id {
		return ModelJob{}, ErrStorage
	}
	raw, err := json.Marshal(ref)
	if err != nil || !bytes.Equal(s.Body, raw) {
		return ModelJob{}, ErrStorage
	}
	if ref.Command != cmd {
		return ModelJob{}, ErrConflict
	}
	prior, err := a.readModel(ref.Job)
	if err != nil || prior.Recipient.Mode != a.mode() {
		return ModelJob{}, ErrStorage
	}
	return prior.Job, nil
}

// 原许可撤销后，用户重新选择同一份证据才能更换本地阅读依据。
// 不改变原命令、传输批准、尝试或结果键，旧选材引用也不会复活。
func (a *App) reuseModel(ctx context.Context, in modelInput, r modelRecord) (ModelJob, error) {
	if r.Job.State == "running" {
		return r.Job, nil
	}
	if r.Job.State != "waiting_review" && r.Job.State != "restricted" {
		return ModelJob{}, ErrConflict
	}
	batch, err := a.offlineWords(ctx, in, r)
	if errors.Is(err, ErrInvalid) && r.Job.State == "restricted" {
		if err := model.Reject(a.data, r.Job.ID, r.Job.Approval, r.Result); err != nil {
			return ModelJob{}, modelError(err)
		}
		saved, err := a.saveModel(r, "invalid")
		return saved.Job, err
	}
	if err != nil {
		return ModelJob{}, err
	}
	current := IMECandidates{IMEInput: IMEInput{Mode: r.wordAttempt().Mode(), Selection: in.selection, Task: r.Job.ID}}
	if err := a.resultFor(ctx, &current, batch, in.status); err != nil {
		return ModelJob{}, err
	}
	if r.Job.State == "restricted" || r.Selection.IMENote != in.selection.IMENote || !slices.Equal(r.Selection.Fields, in.selection.Fields) {
		r.Selection = in.selection
		r, err = a.saveModel(r, "waiting_review")
		if err != nil {
			return ModelJob{}, err
		}
	}
	return r.Job, nil
}
