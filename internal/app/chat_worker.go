package app

import (
	"context"
	"errors"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 打开会话只核对本会话的任务和原尝试。其他模式的中断不能阻止纯本机查询。
func (a *App) sessionUsage(ctx context.Context, jobs []chatRecord) (model.Report, error) {
	if len(jobs) == 0 {
		return model.Report{Simulation: a.service == nil}, ctx.Err()
	}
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
	for _, r := range jobs {
		row := attempts[r.Job.ID]
		if row.Job != "" && !row.Belongs(r.Step, r.Job.Approval, r.Result, r.Recipient) || !a.chatMatches(r, row.State) {
			return model.Report{}, ErrStorage
		}
	}
	return report.ForMode(a.mode()), nil
}

// 问答与理解本句均不使用笔记证据。预览和派发仍需核对所有模式的未决任务和同服务限流。
func (a *App) chatUsage(ctx context.Context, recipient model.Recipient) (model.Report, error) {
	words, err := a.modelRecords(ctx)
	if err != nil {
		return model.Report{}, err
	}
	report, err := a.modelHistory(ctx, words, []string{}, recipient)
	if errors.Is(err, errModelGap) {
		return model.Report{}, ErrStorage
	}
	return report, err
}

func (a *App) chatMatches(r chatRecord, state string) bool {
	switch r.Job.State {
	case "queued", "cancelled", "paused":
		return state == ""
	case "running":
		return state != "" || a.inFlight.approval == r.Job.Approval
	case "not_sent":
		return state == "" || state == "not_sent"
	case "completed", "restricted":
		return state == "received"
	default:
		return r.Job.State == state
	}
}

// CancelChat 只停止所选一轮。先落稳用户决定，已接管的请求仍按原尝试核账。
func (a *App) CancelChat(ctx context.Context, c ModelCancellation) (ModelJob, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !c.valid() || !digestID.MatchString(c.Job) || c.Item > 1 {
		return ModelJob{}, ErrInvalid
	}
	if a.mode() == "local" || a.stopped {
		return ModelJob{}, ErrDenied
	}
	s, err := a.policy.Status()
	if err != nil {
		return ModelJob{}, permissionError(err)
	}
	lock := a.data.CommitLock()
	lock.Lock()
	defer lock.Unlock()
	if err := ctx.Err(); err != nil {
		return ModelJob{}, err
	}
	r, err := a.readChatJob(c.Job)
	if err != nil {
		return ModelJob{}, err
	}
	if r.Recipient.Mode != a.mode() || a.chatSession(s, r.Session).Read == "" {
		return ModelJob{}, ErrDenied
	}
	if r.Cancel != nil && *r.Cancel == c.CancelCommand {
		return r.Job.forView(), nil
	}
	if r.Cancel != nil || r.Job.Revision != c.ExpectedRevision || r.Job.State != "queued" && r.Job.State != "running" {
		return ModelJob{}, ErrConflict
	}
	// 正式回答与进度分开提交。强停后若回答已落稳，只能补进度，不能再接受停止决定。
	savedAnswer, err := chat.AnswerDigest(a.data, r.Session, r.Job.ID, r.Input, "", nil)
	if err != nil {
		return ModelJob{}, chatError(err)
	}
	if savedAnswer != "" {
		return ModelJob{}, ErrConflict
	}
	r.Cancel = &c.CancelCommand
	r.Job.Cancelled = true
	state := r.Job.State
	if state == "queued" {
		state = "cancelled"
	}
	saved, err := a.saveChatJob(r, state)
	if a.inFlight.approval == r.Job.Approval && a.inFlight.cancel != nil {
		a.inFlight.cancel()
	}
	if a.protocol() {
		a.notifyCleanup()
	}
	return saved.Job.forView(), err
}

// 使用已有的单一后台循环。一轮在途时不领取下一轮，网络等待不持有任务锁。
func (a *App) runChats(ctx context.Context) error {
	if a.mode() == "local" {
		return nil
	}
	a.mu.Lock()
	jobs, err := a.chatRecords(ctx, "")
	a.mu.Unlock()
	if err != nil {
		return err
	}
	// 排队前的核账依赖所有中断项都已有明确结论，不能让会话号决定能否恢复。
	for _, phase := range []string{"running", "paused", "restricted", "queued"} {
		for _, r := range jobs {
			if r.Recipient.Mode != a.mode() || r.Job.State != phase || r.Job.Cancelled && phase == "restricted" {
				continue
			}
			if err := a.processChat(ctx, r); err != nil {
				return err
			}
		}
	}
	return nil
}

// 派发与中断恢复都重建同一个请求，不把最新上文或新授权换入原轮次。
func (a *App) restoreChat(ctx context.Context, r chatRecord) (model.Request, chat.Turn, error) {
	status, err := a.policy.Status()
	if err != nil {
		return model.Request{}, chat.Turn{}, permissionError(err)
	}
	s := a.chatSession(status, r.Session)
	if s.Read != r.Read || s.Store != r.Store {
		return model.Request{}, chat.Turn{}, ErrDenied
	}
	jobs, err := a.chatRecords(ctx, r.Session)
	if err != nil || r.Seq > uint64(len(jobs)) || jobs[r.Seq-1].Job.ID != r.Job.ID {
		return model.Request{}, chat.Turn{}, ErrStorage
	}
	t, err := a.openTurn(ctx, r, r.Read)
	if err != nil {
		return model.Request{}, chat.Turn{}, err
	}
	q := ChatQuery{Step: r.Step, Tools: r.IntentTemplate == policy.ToolsV2, Subject: r.Subject, Stream: r.Stream, Intake: r.Intake, Session: s.ID, Revision: r.Seq - 1, Input: t.Input}
	// 缺版本的旧协议任务只按原指令重建，不能用当前预览重算后覆盖原批准。
	template := r.IntentTemplate
	if r.Step == policy.Understand && r.Recipient.Stages() && template == "" {
		template = policy.IntentV2
	}
	req, err := a.chatRequest(ctx, q, s, jobs[:r.Seq-1], r.Recipient, template)
	if err != nil {
		return model.Request{}, chat.Turn{}, err
	}
	result, err := req.ResultKey()
	if err != nil || result != r.Result {
		return model.Request{}, chat.Turn{}, ErrConflict
	}
	plan, err := req.Plan()
	if err != nil || plan.Digest() != r.Scope || len(plan.Evidence()) != 1 || plan.Evidence()[0] != r.Evidence {
		return model.Request{}, chat.Turn{}, ErrConflict
	}
	req.Job, req.Approval = r.Job.ID, r.Job.Approval
	if r.Recipient.Stages() {
		req.CheckTurn = func() bool { return a.originalTurnLocked(r) }
	}
	return req, t, nil
}

// 出队时先重建请求再登记领取。接管和保存时须仍是那一版运行任务及其原始消息。
// 回调在提交锁内工作，不能获取应用锁，也不能让暂存依据持有原文。
func (a *App) originalTurnLocked(want chatRecord) bool {
	if want.Job.State == "queued" {
		want.Job.Revision++
		want.Job.State = "running"
	}
	r, err := a.readChatJob(want.Job.ID)
	if err != nil || r != want || r.Job.State != "running" || r.Job.Cancelled {
		return false
	}
	answer, err := a.turnAnswerLocked(r, true)
	return err == nil && answer == ""
}

func (a *App) processChat(ctx context.Context, want chatRecord) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped || a.backup != "" || a.inFlight.cancel != nil || ctx.Err() != nil {
		return ctx.Err()
	}
	r, err := a.readChatJob(want.Job.ID)
	if err != nil || r.Job != want.Job {
		return err
	}
	before := false
	if r.Job.State == "queued" {
		if _, err = a.chatUsage(ctx, r.Recipient); err != nil {
			return err
		}
		blocked, err := a.chatPending(ctx, r.Step, r.Evidence)
		if err != nil {
			return err
		}
		if blocked {
			_, err = a.saveChatJob(r, "not_sent")
			return err
		}
		req, _, err := a.restoreChat(ctx, r)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			_, err = a.saveChatJob(r, "not_sent")
			return err
		}
		r, err = a.saveChatJob(r, "running")
		if err != nil {
			return err
		}
		var send model.Transport
		var work context.Context
		var cancel context.CancelFunc
		if a.protocol() {
			send = a.transport()
			work, cancel = context.WithCancel(ctx)
		} else {
			transfer := a.transfer
			if transfer == nil {
				transfer = model.Fixed(chat.Simulate(*req.Dialogue))
			}
			send = transfer
			work, cancel = context.WithTimeout(ctx, 30*time.Second)
		}
		transport := a.startFlight(work, modelFlight{recipient: r.Recipient, approval: r.Job.Approval, chatRead: r.Read, chatStore: r.Store, cancel: cancel})
		if r.Stream {
			// 临时正文只属于这次传输。接管与最终保存仍按原请求独立复核。
			stream := &chatStream{done: transport.Done(), record: r}
			a.inFlight.stream = stream
			req.Progress = func(text string) {
				a.mu.Lock()
				defer a.mu.Unlock()
				if a.inFlight.stream == stream && transport.Err() == nil {
					stream.text = text
				}
			}
		}
		a.mu.Unlock()
		wait, e := model.Call(work, a.data, a.policy, req, send)
		before = e != nil
		if e == nil {
			_, e = wait(transport)
		}
		a.mu.Lock()
		// 结束等待、撤下临时文字与结算本轮共用任务锁，查询不能看到中间的空窗。
		cancel()
		a.inFlight = modelFlight{}
		if a.protocol() {
			a.notifyCleanup()
		}
		r, err = a.readChatJob(r.Job.ID)
		if err != nil {
			return err
		}
		if e != nil && !before && ctx.Err() != nil {
			return ctx.Err()
		}
	}
	// 重启见到 running 只核实原尝试。即使没有留下足够证据，也不从头执行。
	out, err := a.recoverResponse(r.Job, r.Result)
	if err != nil {
		return modelError(err)
	}
	state := out.State
	switch state {
	case "":
		if r.Job.State == "paused" {
			return nil
		}
		state = "paused"
		if before {
			state = "not_sent"
		}
	case "received":
		if r.Recipient.Stages() {
			return a.finishIsolatedChat(ctx, r, out)
		}
		state = "restricted"
		if !r.Job.Cancelled {
			// 回答已保存而任务进度未更新时，按当前读权核对即可。撤销保存不能使已有回答消失。
			s, e := a.policy.Status()
			if e != nil {
				return permissionError(e)
			}
			if read := a.chatSession(s, r.Session).Read; read != "" {
				stored, e := a.openTurn(ctx, r, read)
				if e != nil {
					return e
				}
				if stored.Answer != "" {
					if !out.Matches(stored.Answer) {
						return ErrStorage
					}
					_, e = a.saveChatJob(r, "completed")
					return e
				}
			}
			if r.Job.State == "restricted" {
				return nil
			}
			req, t, err := a.restoreChat(ctx, r)
			if err == nil {
				answer := chat.Simulate(*req.Dialogue)
				var invalid error
				if r.Step == policy.Understand {
					// 新版演示可能已认得原句。旧尝试确实返回澄清时，只能保存当时的原文。
					if out.Matches(chat.SampleClarification) {
						answer = chat.SampleClarification
					}
					_, invalid = chat.VerifyIntent(t.Question, answer)
				}
				if invalid == nil && out.Matches(answer) {
					t.Answer = answer
					msg := chat.Record{Session: r.Session, Turn: t}
					if err = msg.Save(ctx, a.data, a.policy, r.Store); err != nil {
						return chatError(err)
					}
					state = "completed"
				} else {
					if err = model.Reject(a.data, r.Job.ID, r.Job.Approval, r.Result); err != nil {
						return modelError(err)
					}
					state = "invalid"
				}
			} else if !errors.Is(err, ErrDenied) {
				return err
			}
		}
	}
	_, err = a.saveChatJob(r, state)
	return err
}

// 持应用锁先核对已落稳的原消息，再续验暂存。清理两代之后才更新任务，
// 中断后只核对已有正式回答，不能从已撤下的暂存或演示样本补造内容。
func (a *App) finishIsolatedChat(ctx context.Context, r chatRecord, out model.Outcome) error {
	// 已按原尝试确认送达。消息暂不可核时保留原进度，清理循环仍按期撤下暂存。
	// 下次只复查原任务，不重发。其他任务仍须分别通过核账、查重和接管前复核。
	if _, err := a.chatPublished(r, out); err != nil {
		a.notifyCleanup()
		return ctx.Err()
	}
	state, err := a.verifyChatResponse(ctx, r, out)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, ErrDenied), errors.Is(err, policy.ErrDenied):
		state = "restricted"
	case err != nil:
		return err
	}
	if state == "invalid" {
		err = model.Reject(a.data, r.Job.ID, r.Job.Approval, r.Result)
	} else if out.Staged || out.NeedsCheck {
		err = a.releaseChat(r, out)
	}
	if err != nil {
		return modelError(err)
	}
	if r.Job.State != state {
		_, err = a.saveChatJob(r, state)
	}
	return err
}

// 提交后撤读不影响已保存的正式回答。只有确实还停在首代输入时，清除暂存才会失去结果。
func (a *App) releaseChat(r chatRecord, out model.Outcome) error {
	saved, err := a.chatPublished(r, out)
	if err != nil {
		return model.ErrStorage
	}
	if !saved {
		return model.DiscardChat(a.data, r.Job.ID, r.Job.Approval, out)
	}
	return model.ClearResponse(a.data, r.Job.ID, r.Job.Approval, out)
}

func (a *App) verifyChatResponse(ctx context.Context, r chatRecord, out model.Outcome) (string, error) {
	s, err := a.policy.Status()
	if err != nil {
		return "", permissionError(err)
	}
	session := a.chatSession(s, r.Session)
	if session.Read == "" {
		return "restricted", nil
	}
	stored, err := a.openTurn(ctx, r, session.Read)
	if err != nil {
		return "", err
	}
	if stored.Answer != "" {
		if !out.Matches(stored.Answer) {
			return "", ErrStorage
		}
		if r.Step == policy.Understand {
			if _, err := r.intent(stored); err != nil {
				return "", ErrStorage
			}
		}
		return "completed", nil
	}
	if r.Job.Cancelled || !out.Staged || !s.CanStage(r.Job.Approval, r.Scope) {
		return "restricted", nil
	}
	req, t, err := a.restoreChat(ctx, r)
	if err != nil {
		return "", err
	}
	answer, stage, err := model.ReadResponse(ctx, a.data, a.policy, req)
	if err != nil {
		return "", modelError(err)
	}
	if !out.Matches(answer) {
		return "", ErrStorage
	}
	// 由会话保存入口按暂存清单的原用途验证原句。合法回执也可能含有不可用的意图。
	t.Answer = answer
	msg := chat.Record{Session: r.Session, Turn: t}
	if err = msg.SaveStaged(ctx, a.data, a.policy, r.Store, stage); err != nil {
		if errors.Is(err, chat.ErrInput) {
			return "invalid", nil
		}
		return "", chatError(err)
	}
	return "completed", nil
}
