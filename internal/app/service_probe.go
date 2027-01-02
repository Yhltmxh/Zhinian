package app

import (
	"context"
	"crypto/rand"
	"slices"
	"strings"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ServiceProbeQuestion 是开发试调唯一允许的合成输入，不接受外部正文或历史。
const ServiceProbeQuestion = "请只回复 OK。"

// ServiceProbePreview 只供开发者核对测试目录中的全局设置，不含凭据或会话内容。
type ServiceProbePreview struct {
	// Profile 是本次需要用户核对的完整接收方和模型参数。
	Profile model.Profile
	// Messages 是本次试调的完整系统指令和合成问题，不包含历史。
	Messages []policy.Message
	// Review 用于跨进程核对配置和发送范围，本身不能授权。
	Review string
	// head 保留本进程签收新会话所需的完整策略身份。
	head policy.Head
	// recipient 供签收前再次比对设置和凭据版本。
	recipient model.Recipient
}

// PreviewServiceProbe 在独占的测试实例中只查本机记录，不解密、不建立会话、不联网。
func (a *App) PreviewServiceProbe(ctx context.Context) (ServiceProbePreview, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var v ServiceProbePreview
	if err := ctx.Err(); err != nil {
		return v, err
	}
	if a.stopped || a.worker != nil || a.service == nil {
		return v, ErrDenied
	}
	r, err := a.resolveModel(false, false)
	if err != nil {
		return v, modelError(err)
	}
	jobs, err := a.listChatJobs(ctx)
	if err != nil {
		return v, err
	}
	if jobs.Gap || jobs.Overall.Uncertain != 0 {
		return v, ErrConflict
	}
	for _, row := range jobs.Jobs {
		if row.Task.State == "queued" || row.Task.State == "running" {
			return v, ErrConflict
		}
	}
	head := jobs.Head
	messages, err := chat.Prepare(chat.Input{Question: ServiceProbeQuestion}, nil, r.Profile.ContextTokens-r.Profile.OutputTokens)
	if err != nil {
		return v, chatError(err)
	}
	if len(messages) != 2 || messages[0].Role != "system" || messages[1] != (policy.Message{Role: "user", Content: ServiceProbeQuestion}) {
		return v, ErrConflict
	}
	v = ServiceProbePreview{Profile: r.Profile, Messages: messages, head: head, recipient: r}
	// 首次授权前身份只在进程内有效。核对值绑定持久的设置与随机凭据版本。
	// 首次授权之后再绑定完整策略身份和修订，旧核对值不能用于下一次发送。
	if head.Revision == 0 {
		head.Identity = ""
	}
	v.Review = chatDigest([]any{"service-probe-v1", r.Fingerprint(), messages, head})
	return v, nil
}

// ServiceProbeResult 只交付测试结论和原尝试的用量，不交付回答或原始错误。
type ServiceProbeResult struct {
	// Matched 表示已核实保存的回答去除首尾空白后只有 OK。
	Matched bool
	// Usage 只统计本次新会话的一轮，保留未知计数。
	Usage model.Totals
}

// 每个许可各用独立命令键，修订取自上一步实际回执。
func probeDecision(head policy.Head) Decision {
	return Decision{ExpectedIdentity: head.Identity, ExpectedRevision: head.Revision, RequestKey: checksum([]byte(rand.Text()))[:32]}
}

// RunServiceProbe 仅由测试目录的单次命令调用。调用方须已获准使用凭据、建立并读取
// 测试会话、发送固定问题、承担一次费用和暂存回答。核对值过期或结果不明时不能补发。
func (a *App) RunServiceProbe(ctx context.Context, review string) (ServiceProbeResult, error) {
	var result ServiceProbeResult
	v, err := a.PreviewServiceProbe(ctx)
	if err != nil {
		return result, err
	}
	if review == "" || review != v.Review {
		return result, ErrConflict
	}
	session, err := a.StartChat(ctx, ChatStart{Decision: probeDecision(v.head), Mode: "live", Open: true})
	if err != nil {
		return result, err
	}
	empty, err := a.ChatTurns(ctx, session)
	if err != nil {
		return result, err
	}
	intake, err := a.AllowChatInput(ctx, ChatRead{Decision: probeDecision(empty.Head), Session: session})
	if err != nil {
		return result, err
	}
	q := ChatQuery{Session: session, Intake: intake.ID, Input: chat.Input{Question: ServiceProbeQuestion}}
	preview, err := a.PreviewChat(ctx, q)
	if err != nil {
		return result, err
	}
	if preview.Recipient != v.recipient || !slices.Equal(preview.Messages, v.Messages) ||
		preview.Pending || preview.Retry != "" || a.ConfirmDelivery(ctx, preview) != nil {
		return result, ErrConflict
	}
	job, err := a.SubmitChat(ctx, ChatSubmission{
		Decision: probeDecision(preview.Head), ChatQuery: q, Scope: preview.Scope, Ticket: preview.Ticket,
		Dispatch: true, Charge: true, Stage: true,
	})
	if err != nil {
		return result, err
	}
	// 只推进这次签收的请求，不能用一次试调顺带执行其他历史任务。
	defer a.watchResponses(ctx)()
	if err = a.processChat(ctx, chatRecord{Job: job}); err != nil {
		return result, err
	}
	view, err := a.ChatTurns(ctx, session)
	if err != nil {
		return result, err
	}
	if len(view.Turns) != 1 || view.Turns[0].Task.ID != job.ID || a.ConfirmDelivery(ctx, view) != nil {
		return result, ErrConflict
	}
	result.Usage = view.Usage.All
	if view.Turns[0].Task.State != "completed" || result.Usage.Count != 1 || result.Usage.Uncertain != 0 {
		return result, ErrConflict
	}
	result.Matched = strings.TrimSpace(view.Turns[0].Answer) == "OK"
	return result, nil
}
