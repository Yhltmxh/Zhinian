package app

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// MessageRef 引用一条已签收记录。每次查询只取当前结果，不复制正文、标题、路径或命令键。
type MessageRef struct {
	// ID 为任务号、备份或词表签收号，打开时必须回原入口重新核对。
	ID string `json:"id"`
	// Kind 标明 demo、import、backup 或 ime，决定可用的原记录入口。
	Kind string `json:"kind"`
	// Event 为原任务的 paused、completed、cancelled 或备份的 verified、failed。
	// 词表记录引用 exported、expired 或 cancelled。备份和词表的待核对项均为 review。
	Event string `json:"event"`
	// Updated 是原记录的进度时间，刷新不改变它。
	Updated time.Time `json:"updated"`
}

// MessageList 仅供已配对的用户查看。每组按更新时间倒序，无法核实的来源单独标记。
type MessageList struct {
	// Todos 包括暂停的归档与尚需人工核对的备份和词表导出。
	Todos []MessageRef `json:"todos"`
	// Updates 只显示其余已结束的记录，不代表所有项目均已成功。
	Updates []MessageRef `json:"updates"`
	// IsolatedJobs 是没有可靠任务详情的隔离数，不能据此猜测任务号。
	IsolatedJobs int `json:"isolatedJobs"`
	// IsolatedBackups 是无法给出可靠回执的备份数。
	IsolatedBackups int `json:"isolatedBackups"`
	// JobsUnavailable 为真时任务清单整体不可用，不能据空列表声称没有任务。
	JobsUnavailable bool `json:"jobsUnavailable"`
	// BackupsUnavailable 为真时仍能查看已签收任务的状态，尤其是因授权记录异常而暂停的归档。
	BackupsUnavailable bool `json:"backupsUnavailable"`
	// IMEUnavailable 表示无法核对词表签收来源。正常时保持原消息格式。
	IMEUnavailable bool `json:"imeUnavailable,omitzero"`
	// imeHead 与 imeRefs 只在交付前复核，避免把补记暂停前的成功消息交给页面。
	imeHead policy.Head
	imeRefs []MessageRef
	// backupHead 仅供交付前复核读取备份清单时的授权，不发给页面。
	backupHead policy.Head
	// backupTarget 用于复核同一目标选择，未挂载时为空。
	backupTarget string
}

// Messages 只汇总原记录，不执行、重试或标记已读。撤权或目标变化可使未交付的视图失效。
// 工作台移交前须将原返回值交给 ConfirmDelivery，打开消息后再按原记录查询。
func (a *App) Messages(ctx context.Context) (MessageList, error) {
	var result MessageList
	if err := ctx.Err(); err != nil {
		return result, err
	}
	jobs, err := a.jobs(ctx)
	if err != nil {
		result.JobsUnavailable = true
	} else {
		result.IsolatedJobs = jobs.Isolated
		for _, j := range jobs.Jobs {
			m := MessageRef{ID: j.ID, Kind: j.Kind, Event: j.State, Updated: j.Updated}
			switch j.State {
			case "paused":
				result.Todos = append(result.Todos, m)
			case "completed", "cancelled":
				result.Updates = append(result.Updates, m)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return MessageList{}, err
	}
	backups, err := a.Backups(ctx)
	if err != nil {
		result.BackupsUnavailable = true
	} else {
		result.backupHead = backups.Head
		result.backupTarget = backups.Target.ID
		result.IsolatedBackups = backups.Isolated
		for _, j := range backups.Jobs {
			m := MessageRef{ID: j.ID, Kind: "backup", Event: j.State, Updated: j.Updated}
			if j.Review && !j.Reviewed {
				m.Event = "review"
				result.Todos = append(result.Todos, m)
			} else if j.State == "verified" || j.State == "failed" {
				result.Updates = append(result.Updates, m)
			}
		}
	}
	a.mu.Lock()
	result.imeHead, result.imeRefs, err = a.imeMessageRefs(ctx)
	a.mu.Unlock()
	if err != nil {
		result.IMEUnavailable = true
	} else {
		for _, m := range result.imeRefs {
			if m.Event == "review" {
				result.Todos = append(result.Todos, m)
			} else {
				result.Updates = append(result.Updates, m)
			}
		}
	}
	byUpdate := func(x, y MessageRef) int {
		if order := y.Updated.Compare(x.Updated); order != 0 {
			return order
		}
		return strings.Compare(x.ID, y.ID)
	}
	slices.SortFunc(result.Todos, byUpdate)
	slices.SortFunc(result.Updates, byUpdate)
	if err := ctx.Err(); err != nil {
		return MessageList{}, err
	}
	return result, nil
}

// 调用方持有 a.mu。只投影私有签收和回执，词表消息不枚举或读取导出成品，不补写进度。
func (a *App) imeMessageRefs(ctx context.Context) (policy.Head, []MessageRef, error) {
	b, h, err := a.readIMELedger(ctx)
	if err != nil {
		return policy.Head{}, nil, err
	}
	var refs []MessageRef
	for _, t := range h {
		job := t.view(a.imeActive.id)
		if job.ID == a.imeHold {
			job.State = "review"
		}
		switch job.State {
		case "exported", "expired", "cancelled", "review":
			refs = append(refs, MessageRef{ID: job.ID, Kind: "ime", Event: job.State, Updated: job.Updated})
		}
	}
	return b.status.Head, refs, nil
}
