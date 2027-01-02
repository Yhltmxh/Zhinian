package app

import (
	"context"
	"errors"
	"slices"

	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ChatActivity 只列签收进度。问题、建议和回答须重新打开原会话后按权读取。
type ChatActivity struct {
	// Task 是原签收和取消的依据。
	Task ModelJob `json:"task"`
	// Step 区分普通问答与词典操作意图理解。
	Step string `json:"step"`
	// Tools 仅在能打开原会话时标明本轮来自连续对话，旧的手动意图仍回到逐条预览。
	Tools bool `json:"tools,omitzero"`
	// Session 无阅读许可时隐藏，禁止从任务页打开。
	Session string `json:"session"`
}

// ChatJobs 在同一次核账中分列本实例的三种用途。笔记任务明细沿用词表入口。
type ChatJobs struct {
	// Live 区分可按批准派发的正式服务与只提供预览的实例，不能当作发送许可。
	Live bool `json:"live,omitzero"`
	// Head 在交付时复核撤权和记录变化。
	Head policy.Head `json:"head"`
	// Simulation 在固定演示和本机 HTTPS 隔离验证中均表示合成用量。
	Simulation bool `json:"simulation"`
	// Gap 表示有任务缺少原尝试，仍可查进度，但不能将空汇总理解为零次。
	Gap bool `json:"gap"`
	// CleanupPending 提醒本机暂存清理或发布状态仍待核实，不提供任何目录、任务或回答线索。
	CleanupPending bool `json:"cleanupPending,omitzero"`
	// Jobs 只含会话签收的轮次。
	Jobs []ChatActivity `json:"jobs"`
	// Questions 只计普通问答。
	Questions model.Report `json:"questions"`
	// Intent 只计理解本句。
	Intent model.Report `json:"intent"`
	// Words 是已有笔记建议面板的同口径合计。
	Words model.Totals `json:"words"`
	// WordModels 供调用者按模型复核跨用途的累加，不附笔记和问题正文。
	WordModels []model.ModelUsage `json:"wordModels"`
	// Models 按实际模型分组，与各用途分组不能累加。
	Models []model.ModelUsage `json:"models"`
	// Overall 是三种用途的总计，缺失和溢出分别保留。
	Overall model.Totals `json:"overall"`
}

// ListChatJobs 不调用模型或读取正文。用量归属不完整时不显示部分总计。
func (a *App) ListChatJobs(ctx context.Context) (ChatJobs, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.listChatJobs(ctx)
}

func (a *App) listChatJobs(ctx context.Context) (ChatJobs, error) {
	if a.stopped {
		return ChatJobs{}, ErrStopped
	}
	s, err := a.policy.Status()
	if err != nil {
		return ChatJobs{}, permissionError(err)
	}
	out := ChatJobs{Head: s.Head, Simulation: a.imeDemo || a.trial != nil, Live: a.service != nil, CleanupPending: a.cleanupPending}
	if a.mode() == "local" {
		return out, nil
	}
	words, err := a.modelRecords(ctx)
	if err != nil {
		return ChatJobs{}, err
	}
	report, err := a.modelHistory(ctx, words, nil, model.Recipient{})
	if errors.Is(err, errModelGap) {
		out.Gap = true
	} else if err != nil {
		return ChatJobs{}, err
	}
	jobs, err := a.chatRecords(ctx, "")
	if err != nil {
		return ChatJobs{}, err
	}
	for _, j := range jobs {
		if j.Recipient.Mode != a.mode() {
			continue
		}
		if j.Job.State == "paused" {
			out.Gap = true
		}
		row := ChatActivity{Task: j.Job.forView(), Step: j.Step}
		if session := a.chatSession(s, j.Session); session.Read != "" {
			row.Session, row.Tools = j.Session, policy.DictionaryTools(j.IntentTemplate)
		}
		out.Jobs = append(out.Jobs, row)
	}
	slices.SortStableFunc(out.Jobs, func(a, b ChatActivity) int { return b.Task.Created.Compare(a.Task.Created) })
	if out.Gap {
		// 任何一份尝试缺失时，不能把仍可见的小计显示成全部。任务本身仍可单独核对。
		out.Questions = model.Report{Simulation: out.Simulation}
		out.Intent = model.Report{Simulation: out.Simulation}
		return out, nil
	}
	out.Questions = report.ForStep(policy.Ask)
	out.Intent = report.ForStep(policy.Understand)
	notes := report.ForStep("dictionary.suggest")
	out.Words, out.WordModels = notes.All, notes.Models
	out.Models, out.Overall = report.Models, report.All
	if out.Overall.Count != out.Questions.All.Count+out.Intent.All.Count+out.Words.Count {
		return ChatJobs{}, ErrStorage
	}
	return out, ctx.Err()
}
