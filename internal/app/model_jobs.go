package app

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"slices"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ModelSubmission 是与演示决定分开的单次派发提交，不接收请求正文或回答。
type ModelSubmission struct {
	// Charge 在新建正式请求时单独确认平台计费，复用旧任务不得携带。
	Charge bool `json:"charge,omitzero"`
	// ModelApproval 原样引用已核对的预览。
	ModelApproval
	// Dispatch 必须明确为真，才可签收后台任务。
	Dispatch bool `json:"dispatch"`
	// Stage 仅在协议派发时另批本机暂存，复用原结果时不得附带。
	Stage bool `json:"stage,omitzero"`
	// Reuse 非空时只核对并复用指定的完整回执，绝不签收新任务。与 Dispatch 互斥。
	Reuse string `json:"reuse,omitzero"`
	// Retry 原样回传预览的风险依据。新派发前须另行确认，复用只核对原任务。
	Retry string `json:"retry,omitzero"`
}

// ModelJob 是本地签收回执。进度中不包含候选和来源，须通过独立的阅读入口接手。
type ModelJob struct {
	// ID 在重交、重启与跨入口接手时保持不变。
	ID string `json:"id"`
	// Revision 是任务自身进度，不代替审阅修订。
	Revision uint64 `json:"revision"`
	// Approval 供独立撤销派发使用，不授权目录或结果阅读。
	Approval string `json:"approval"`
	// State 词条建议以 waiting_review 表示待审，普通问答以 completed 表示已落稳回答。
	State string `json:"state"`
	// Cancelled 表示已明确请求停止，不改变已交接请求的送达事实。
	Cancelled bool `json:"cancelled"`
	// Created 是签收时刻。
	Created time.Time `json:"created"`
	// Model 在签收时固定。交付旧演示任务时用 model.DisplayName 遮蔽疑似凭据的名称，核账须读原任务。
	Model string `json:"model"`
	// Custom 与签收时的接收方一致。缺省沿用旧任务的演示或预设校验。
	Custom bool `json:"custom,omitzero"`
}

// 只转换交付副本。核对旧任务、处理重交和保存修订仍用原始模型名。
func (j ModelJob) forView() ModelJob {
	j.Model = model.DisplayName(j.Model)
	return j
}

// ModelJobs 只读查询进度，用量每次从原尝试重算。
type ModelJobs struct {
	// Head 给用户针对当前修订撤销单次批准。
	Head policy.Head `json:"head"`
	// Simulation 表示本实例开放本机离线试用。
	Simulation bool `json:"simulation"`
	// Live 仅表示当前工作台允许逐次批准正式请求，不能充当派发许可。
	Live bool `json:"live,omitzero"`
	// Jobs 新任务在前，跨页按任务号接手。
	Jobs []ModelJob `json:"jobs"`
	// Gap 表示任务与尝试对不上。保留任务状态，禁止将不完整用量作为合计。
	Gap bool `json:"gap"`
	// Usage 的统计独立于业务任务终态。
	Usage model.Report `json:"usage"`
}

type modelRecord struct {
	// Schema 限制本版签收格式，损坏时禁止按空队列处理。
	Schema int `json:"schema"`
	// Job 是对外提供的最少进度。
	Job ModelJob `json:"job"`
	// Command 用于原键原参重交，不保存签名或提交正文。
	Command string `json:"command"`
	// Selection 只存本地续验用的笔记、字段与其用途引用，重选后须再次与原结果键比对。
	Selection IMEMaterials `json:"selection"`
	// Evidence 仅保留稳定的版本摘要，尝试缺失时也能拦住相同证据。
	Evidence []string `json:"evidence"`
	// Recipient 是唯一核对过的选项，不能替换为后来默认。
	Recipient model.Recipient `json:"recipient"`
	// Cancel 单独记录任务内的取消键和用户看到的修订。
	Cancel *CancelCommand `json:"cancel,omitzero"`
	// WordRecord 在协议回答完成业务校验后记录本批结果指纹。没有正文或阅读许可。
	WordRecord string `json:"wordRecord,omitzero"`
	// Result 绑定步骤、证据、模板与模型参数。
	Result string `json:"result"`
}

func (r modelRecord) valid() bool {
	j := r.Job
	if r.Schema != 1 || !digestID.MatchString(j.ID) || !grantName.MatchString(j.Approval) || j.Created.IsZero() || !digestID.MatchString(r.Command) || !digestID.MatchString(r.Result) || r.Recipient.Revision == 0 || j.Model != r.Recipient.Profile.Name || j.Custom != r.Recipient.Profile.Custom {
		return false
	}
	if !r.Recipient.Valid() || r.Recipient.Mode == "local" {
		return false
	}
	s := r.Selection
	if !digestID.MatchString(s.Note) || !grantName.MatchString(s.Read) || len(s.Fields) < 1 || len(s.Fields) > 65 {
		return false
	}
	if r.Recipient.Mode == "" && (len(s.Fields) != 2 || r.WordRecord != "") {
		return false
	}
	if r.WordRecord != "" {
		if !digestID.MatchString(r.WordRecord) || j.State != "waiting_review" && j.State != "invalid" {
			return false
		}
	} else if r.Recipient.Stages() && j.State == "waiting_review" {
		return false
	}
	seen := make(map[string]bool)
	for _, f := range s.Fields {
		if !digestID.MatchString(f.ID) || seen[f.ID] || !grantName.MatchString(f.Grant) {
			return false
		}
		seen[f.ID] = true
	}
	if len(r.Evidence) != len(s.Fields) {
		return false
	}
	for _, version := range r.Evidence {
		if !digestID.MatchString(version) {
			return false
		}
	}
	if j.Cancelled != (r.Cancel != nil) {
		return false
	}
	terminal := uint64(3)
	if r.Cancel != nil {
		if !r.Cancel.valid() || r.Cancel.Item > 1 {
			return false
		}
		if r.Cancel.ExpectedRevision == 1 {
			return j.State == "cancelled" && j.Revision == 2
		}
		if r.Cancel.ExpectedRevision >= 3 {
			return r.Recipient.Stages() && r.WordRecord != "" && j.Revision >= r.Cancel.ExpectedRevision+1 && (j.State == "waiting_review" || j.State == "invalid")
		}
		if r.Cancel.ExpectedRevision != 2 {
			return false
		}
		terminal++
	}
	switch j.State {
	case "queued":
		return !j.Cancelled && j.Revision == 1
	case "running":
		return j.Revision == terminal-1
	case "waiting_review":
		return j.Revision >= terminal
	case "unverified", "not_sent", "unknown", "invalid", "restricted", "limited", "rejected", "paused":
		return j.Revision >= terminal
	}
	return false
}

// 不用不完整或改名的记录推断此前没有请求。
func (a *App) readModel(id string) (modelRecord, error) {
	if !digestID.MatchString(id) {
		return modelRecord{}, ErrInvalid
	}
	s, err := a.data.ReadSnapshot("model-jobs", id)
	if errors.Is(err, os.ErrNotExist) {
		return modelRecord{}, ErrNotFound
	}
	var r modelRecord
	if err != nil || json.Unmarshal(s.Body, &r, json.RejectUnknownMembers(true)) != nil || r.Job.ID != id || r.Job.Revision != s.Revision || !r.valid() {
		return modelRecord{}, ErrStorage
	}
	raw, err := json.Marshal(r)
	if err != nil || !bytes.Equal(raw, s.Body) {
		return modelRecord{}, ErrStorage
	}
	return r, nil
}

// 调用者持任务锁。写失败时可能已落盘，查询前不重复执行。
func (a *App) saveModel(r modelRecord, state string) (modelRecord, error) {
	r.Job.Revision++
	r.Job.State = state
	raw, err := json.Marshal(r)
	if err != nil || !r.valid() {
		return modelRecord{}, ErrStorage
	}
	if _, err = a.data.SaveSnapshot("model-jobs", r.Job.ID, r.Job.Revision-1, raw); err != nil {
		return modelRecord{}, ErrStorage
	}
	return r, nil
}

func (a *App) modelRecords(ctx context.Context) ([]modelRecord, error) {
	ids, err := a.data.SnapshotIDs("model-jobs")
	if err != nil {
		return nil, ErrStorage
	}
	list := make([]modelRecord, 0, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r, err := a.readModel(id)
		if err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	slices.SortFunc(list, func(v, w modelRecord) int { return w.Job.Created.Compare(v.Job.Created) })
	return list, nil
}

// ListModelJobs 只显示任务元数据和当前模式的用量，不触发派发或恢复。
func (a *App) ListModelJobs(ctx context.Context) (ModelJobs, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.listModelJobs(ctx)
}

// 调用方持有应用锁。查询和编码后的交付检查须使用相同的任务和用量口径。
func (a *App) listModelJobs(ctx context.Context) (ModelJobs, error) {
	if a.stopped {
		return ModelJobs{}, ErrStopped
	}
	h, err := a.policy.Head()
	if err != nil {
		return ModelJobs{}, permissionError(err)
	}
	if a.mode() == "local" {
		return ModelJobs{Head: h}, nil
	}
	list, err := a.modelRecords(ctx)
	if err != nil {
		return ModelJobs{}, err
	}
	v := ModelJobs{Head: h, Simulation: a.service == nil, Live: a.service != nil}
	for _, r := range list {
		if r.Recipient.Mode == a.mode() {
			v.Jobs = append(v.Jobs, r.Job.forView())
		}
	}
	v.Usage, err = a.modelHistory(ctx, list, nil, model.Recipient{})
	// 旧面板只列笔记任务。跨用途核对通过后再按步骤取同口径的任务与合计。
	if err == nil {
		v.Usage = v.Usage.ForStep("dictionary.suggest")
	}
	if errors.Is(err, errModelGap) {
		v.Gap = true
		v.Usage = model.Report{Simulation: v.Simulation}
		return v, nil
	}
	if err != nil {
		return ModelJobs{}, modelError(err)
	}
	return v, nil
}

// SubmitModel 用当前原件、策略与预览签收一次后台任务。旧键只查账，范围变化时不自动重发。
// 固定演示限合成样本，协议请求只取已逐项选中的标题和标签。原件失联处理与 PreviewModel 相同。
func (a *App) SubmitModel(ctx context.Context, c ModelSubmission) (ModelJob, error) {
	if a.mode() == "local" || c.Simulation != a.imeDemo || c.Stage != (c.Dispatch && a.protocol()) || c.Charge != (c.Dispatch && a.service != nil) {
		return ModelJob{}, ErrDenied
	}
	id := policy.OfflineJob(c.ExpectedIdentity, c.RequestKey)
	if c.Dispatch == (c.Reuse != "") || (c.Reuse != "" && !digestID.MatchString(c.Reuse)) {
		return ModelJob{}, ErrInvalid
	}
	if id == "" || !digestID.MatchString(c.Scope) || !digestID.MatchString(c.Ticket.Seal) || c.Ticket.Expires <= 0 {
		return ModelJob{}, ErrInvalid
	}
	c.Selection.Fields = slices.Clone(c.Selection.Fields)
	raw, err := json.Marshal(c)
	if err != nil {
		return ModelJob{}, ErrInvalid
	}
	cmd := checksum(raw)
	var job ModelJob
	err = a.withModelInput(ctx, c.Selection, func(in modelInput) error {
		if !a.protocol() && !a.sampleFields(in.fields) {
			return ErrDenied
		}
		if a.backup != "" {
			return ErrBackingUp
		}
		if prior, e := a.priorModel(id, cmd); e == nil {
			job = prior
			return nil
		} else if !errors.Is(e, ErrNotFound) {
			return e
		}
		v, plan, e := a.modelPlan(ctx, in)
		if e != nil {
			return e
		}
		if !v.Offline && v.Recipient.Mode != "live" || v.Scope != c.Scope || v.Head != c.head() || v.Retry != c.Retry {
			return ErrConflict
		}
		if _, _, e := a.policy.PreviewWords(ctx, c.head(), plan, &c.Ticket); e != nil {
			return permissionError(e)
		}
		result, e := in.request(v.Recipient).ResultKey()
		if e != nil {
			return modelError(e)
		}
		// 完整回执先按权向结果所有者核账，不为补用量或重新选择而创建新批准。
		if c.Reuse != "" && v.Existing != c.Reuse {
			return ErrConflict
		}
		if v.Existing != "" {
			r, e := a.readModel(v.Existing)
			if e != nil || r.Result != result || r.Recipient.Mode != a.mode() {
				return ErrStorage
			}
			job, e = a.reuseModel(ctx, in, r)
			if e != nil {
				return e
			}
			return a.recordReuse(id, cmd, job)
		}
		list, e := a.modelRecords(ctx)
		if e != nil {
			return e
		}
		for _, r := range list {
			if r.Result != result {
				continue
			}
			switch r.Job.State {
			case "queued", "running":
				job = r.Job
				return a.recordReuse(id, cmd, job)
			case "waiting_review":
				// 同键仍可复用时已在上面返回。仅在确认无法取回的原回执后另批新任务。
				if !a.protocol() || v.Retry == "" {
					return ErrConflict
				}
			case "unknown", "restricted":
				return ErrConflict
			}
		}
		if v.Pending {
			return ErrConflict
		}
		decision := c.command(policy.Offline)
		decision.Retry = c.Retry
		var receipt policy.Receipt
		var fresh bool
		if a.service != nil {
			decision.Action = policy.Outbound
			receipt, fresh, e = a.policy.ApproveLive(ctx, decision, plan, c.Scope, c.Ticket, c.Stage, c.Charge)
		} else if a.trial != nil {
			receipt, fresh, e = a.policy.ApproveIsolated(ctx, decision, plan, c.Scope, c.Ticket, c.Stage)
		} else {
			receipt, fresh, e = a.policy.ApproveOffline(ctx, decision, plan, c.Scope, c.Ticket)
		}
		if e != nil {
			return permissionError(e)
		}
		// 批准后进程中断且没有签收记录时，不能在新进程复用孤立的旧许可启动任务。
		if !fresh || receipt.Revoked {
			return ErrConflict
		}
		r := modelRecord{Schema: 1, Job: ModelJob{ID: id, Approval: receipt.ID, Created: time.Now().UTC(), Model: v.Recipient.Profile.Name, Custom: v.Recipient.Profile.Custom}, Command: cmd, Selection: in.selection, Evidence: plan.Evidence(), Recipient: v.Recipient, Result: result}
		saved, e := a.saveModel(r, "queued")
		if e != nil {
			return e
		}
		job = saved.Job
		a.notifyWorker()
		return nil
	})
	return job.forView(), err
}
