package app

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"slices"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ChatQuery 由本机重建角色与历史，词典工具另可绑定仅在本机核对的目标引用。
type ChatQuery struct {
	// Tools 只为当前消息请求两个固定工具。缺省使用原问答或手动意图模板。
	Tools bool `json:"tools,omitzero"`
	// Subject 是当前会话的限时本机引用。仅参与批准与接续，不进模型正文。
	Subject string `json:"subject,omitzero"`
	// Intake 是只给本会话一次本机预览的临时接收号。
	Intake string `json:"intake"`
	// Session 在当前实例的读取和保存许可均须有效。
	Session string `json:"session"`
	// Revision 等于已签收的轮数，拒绝旧页另起分支。
	Revision uint64 `json:"revision"`
	// Step 默认普通问答。工具与手动意图使用本句范围和词典设置。
	Step string `json:"step,omitzero"`
	// Stream 仅由连续对话为正式 DeepSeek 普通问答选择。
	Stream bool `json:"stream,omitzero"`
	// Input 只允许引用同一会话中已成功的轮次。
	chat.Input
}

// ChatPreview 在交付时复核，不能单独用于派发。
type ChatPreview struct {
	// Stream 与实际批准的接收方式一致，不能在派发时切换。
	Stream bool `json:"stream,omitzero"`
	// Step 是核准的用途，不得替换。
	Step string `json:"step"`
	// Template 是批准清单内的固定指令版本，与账号设置修订分别核对。
	Template string `json:"template"`
	// Head 必须沿用于提交本次批准。
	Head policy.Head `json:"head"`
	// Scope 固定本次全部输入与接收选项。
	Scope string `json:"scope"`
	// Ticket 在当前进程内短期有效。
	Ticket policy.PreviewSeal `json:"ticket"`
	// Recipient 只展示确认需要的账号和模型设置。
	Recipient model.Recipient `json:"recipient"`
	// Messages 为用户可以展开核对的全部消息。
	Messages []policy.Message `json:"messages"`
	// Retry 非空时须提示并确认已有失败或无法取回原结果的重复请求风险。
	Retry string `json:"retry,omitzero"`
	// Pending 表示原尝试的送达或保存尚待核对，不可提交。
	Pending bool `json:"pending"`
	query   ChatQuery
}

// ChatSubmission 只批准一次核对过的发送。正式问答一次操作明确三项决定，后台逐项校验。签收后重交只取原任务。
type ChatSubmission struct {
	// Charge 只在正式派发时确认接受平台计费。缺失或为假不能借用离线批准。
	Charge bool `json:"charge,omitzero"`
	// Decision 约束原键、主体和批准修订。
	Decision
	// ChatQuery 重新解析所有引用，不接收请求载荷。
	ChatQuery
	// Scope 从本次预览取得。
	Scope string `json:"scope"`
	// Ticket 不得跨进程或超时使用。
	Ticket policy.PreviewSeal `json:"ticket"`
	// Retry 仅在另行确认风险后返回本次预览所列依据。
	Retry string `json:"retry,omitzero"`
	// Dispatch 必须由明确的用户操作置为真。
	Dispatch bool `json:"dispatch"`
	// Stage 只允许在原预览期限内为该轮在本机暂存回答，固定演示不使用。
	Stage bool `json:"stage,omitzero"`
}

// 只保存任务与冻结引用。原问题和回答由 chat 持有，送达和用量只查 model。
type chatRecord struct {
	// Subject 绑定用户发送时的本机指代，失效后不能借用另一个对象。
	Subject string `json:"subject,omitzero"`
	// Schema 只允许当前签收格式。
	Schema int `json:"schema"`
	// Job 是签收与进度的唯一记录。
	Job ModelJob `json:"job"`
	// Session 绑定所属本机会话。
	Session string `json:"session"`
	// Intake 只保留原接收号供重建核对，不能据此再接收一句。
	Intake string `json:"intake"`
	// Seq 是会话内从一开始的连续序号。
	Seq uint64 `json:"seq"`
	// Step 标识此次用途，不能更换。
	Step string `json:"step"`
	// Stream 随签收冻结。缺省对应原有整条响应，旧任务按原报文重建。
	Stream bool `json:"stream,omitzero"`
	// IntentTemplate 只记录协议意图的签收版本。旧记录缺省表示 v2，原字节仍须能逐字核对。
	IntentTemplate string `json:"intentTemplate,omitzero"`
	// Read 是签收时的会话读取许可。
	Read string `json:"read"`
	// Store 是签收时的会话保存许可，恢复时不能借用新授权。
	Store string `json:"store"`
	// Recipient 固定接收方与选项。
	Recipient model.Recipient `json:"recipient"`
	// Input 验证消息所有者返回的输入。
	Input string `json:"input"`
	// Evidence 在原尝试缺失时仍可阻止重叠派发。
	Evidence string `json:"evidence"`
	// Scope 绑定批准时的输入、模板和模型。
	Scope string `json:"scope"`
	// Result 是交给模型入口核对的原结果键。
	Result string `json:"result"`
	// Command 仅用于同键重交核对，不保存请求正文。
	Command string `json:"command"`
	// Cancel 保存停止决定供重交查回。
	Cancel *CancelCommand `json:"cancel,omitzero"`
}

func (r chatRecord) valid() bool {
	j := r.Job
	if !r.Recipient.Valid() || r.Recipient.Mode == "local" {
		return false
	}
	if r.Subject != "" && (!policy.DictionaryTools(r.IntentTemplate) || !digestID.MatchString(r.Subject)) {
		return false
	}
	if r.Stream && (r.Step != policy.Ask || r.Recipient.Mode != "live" || !r.Recipient.Profile.DeepSeek()) {
		return false
	}
	if r.IntentTemplate != "" && (r.Step != policy.Understand || !r.Recipient.Stages() || r.IntentTemplate != policy.IntentV3 && (!policy.DictionaryTools(r.IntentTemplate) || !r.Recipient.Profile.DeepSeek())) {
		return false
	}
	if r.Schema != 1 || r.Recipient.Revision == 0 || !digestID.MatchString(r.Evidence) || j.Created.IsZero() || j.Revision == 0 || j.Model == "" || j.Model != r.Recipient.Profile.Name || j.Custom != r.Recipient.Profile.Custom || j.Cancelled != (r.Cancel != nil) || r.Seq == 0 || (r.Step != policy.Ask && r.Step != policy.Understand) || r.Step == policy.Ask && r.Recipient.Override {
		return false
	}
	for _, id := range []string{r.Session, j.ID, r.Input, r.Scope, r.Result, r.Command} {
		if !digestID.MatchString(id) {
			return false
		}
	}
	for _, g := range []string{r.Read, r.Store, r.Job.Approval, r.Intake} {
		if !grantName.MatchString(g) {
			return false
		}
	}
	switch j.State {
	case "queued", "running", "completed", "cancelled", "restricted", "not_sent", "unknown", "rejected", "limited", "invalid", "paused":
		return true
	}
	return false
}
func (a *App) readChatJob(id string) (chatRecord, error) {
	s, err := a.data.ReadSnapshot("chat-jobs", id)
	if errors.Is(err, os.ErrNotExist) {
		return chatRecord{}, ErrNotFound
	}
	var r chatRecord
	if err != nil || json.Unmarshal(s.Body, &r, json.RejectUnknownMembers(true)) != nil || r.Job.ID != id || s.Revision != r.Job.Revision || !r.valid() {
		return chatRecord{}, ErrStorage
	}
	raw, err := json.Marshal(r)
	if err != nil || !bytes.Equal(raw, s.Body) {
		return chatRecord{}, ErrStorage
	}
	return r, nil
}
func (a *App) saveChatJob(r chatRecord, state string) (chatRecord, error) {
	r.Job.Revision++
	r.Job.State = state
	raw, err := json.Marshal(r)
	if err != nil || !r.valid() {
		return chatRecord{}, ErrStorage
	}
	if _, err = a.data.SaveSnapshot("chat-jobs", r.Job.ID, r.Job.Revision-1, raw); err != nil {
		return chatRecord{}, ErrStorage
	}
	return r, nil
}

// 同一会话严格按原签收顺序恢复。缺项不能用后续输入填补。
func (a *App) chatRecords(ctx context.Context, session string) ([]chatRecord, error) {
	ids, err := a.data.SnapshotIDs("chat-jobs")
	if err != nil {
		return nil, ErrStorage
	}
	var jobs []chatRecord
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r, err := a.readChatJob(id)
		if err != nil {
			return nil, err
		}
		if session == "" || session == r.Session {
			jobs = append(jobs, r)
		}
	}
	slices.SortFunc(jobs, func(a, b chatRecord) int {
		if a.Session != b.Session {
			return cmp.Compare(a.Session, b.Session)
		}
		return cmp.Compare(a.Seq, b.Seq)
	})
	var last chatRecord
	for _, r := range jobs {
		if last.Session != r.Session {
			last = chatRecord{}
		}
		if r.Seq != last.Seq+1 {
			return nil, ErrStorage
		}
		last = r
	}
	return jobs, nil
}

// 预览、批准和出队都用同一入口重读所选上文。调用者已持有任务锁。
func (a *App) chatRequest(ctx context.Context, q ChatQuery, s ChatSession, prior []chatRecord, r model.Recipient, intentTemplate string) (model.Request, error) {
	if s.ID != q.Session || s.Read == "" || s.Store == "" {
		return model.Request{}, ErrDenied
	}
	if q.Revision != uint64(len(prior)) {
		return model.Request{}, ErrConflict
	}
	if q.Step != policy.Ask && q.Step != "" && q.Step != policy.Understand {
		return model.Request{}, ErrInvalid
	}
	// 工具仅按这一次预览启用。旧版工具记录没有 Tools 位，只能在恢复已签收任务时重建。
	if q.Tools {
		if intentTemplate != "" && intentTemplate != policy.ToolsV2 {
			return model.Request{}, ErrInvalid
		}
		intentTemplate = policy.ToolsV2
	}
	if policy.DictionaryTools(intentTemplate) {
		if q.Step != policy.Understand || q.Stream || !r.Stages() || !r.Profile.DeepSeek() {
			return model.Request{}, ErrDenied
		}
	}
	if q.Subject != "" && (!policy.DictionaryTools(intentTemplate) || !digestID.MatchString(q.Subject)) {
		return model.Request{}, ErrInvalid
	}
	if q.Step == policy.Understand && len(q.History) != 0 {
		return model.Request{}, ErrInvalid
	}
	var complete []string
	for _, prev := range prior {
		if prev.Session != s.ID || prev.Job.State == "running" || prev.Job.State == "queued" {
			return model.Request{}, ErrConflict
		}
		if prev.Step == policy.Ask && prev.Job.State == "completed" && slices.Contains(q.History, prev.Job.ID) {
			if _, err := a.openTurn(ctx, prev, s.Read); err != nil {
				return model.Request{}, err
			}
			complete = append(complete, prev.Job.ID)
		}
	}
	// 输入摘要不随返回方式改变。派发清单另外绑定流式选项，不能用换协议绕开未决尝试。
	stream := q.Stream
	q.Stream = false
	if q.Step == policy.Ask {
		q.Step = ""
	}
	base := policy.Dialogue{Session: s.ID, Version: chatDigest(q), Read: s.Read, Store: s.Store}
	var x policy.Dialogue
	var err error
	available := r.Profile.ContextTokens - r.Profile.OutputTokens
	if q.Step == policy.Understand {
		if r.Mode != "" {
			base.Template = intentTemplate
			x, err = chat.UnderstandObject(base, q.Input, available)
		} else {
			x, err = chat.Understand(base, q.Input, available)
		}
	} else {
		x, err = chat.Compose(ctx, a.data, a.policy, base, q.Input, complete, available)
	}
	if err != nil {
		return model.Request{}, chatError(err)
	}
	return model.Request{Recipient: r, Dialogue: &x, Stream: stream, Available: a.responseAvailable}, nil
}

// PreviewChat 只在本机核对问题与可用的完整问答，未提交内容不进入历史。
func (a *App) PreviewChat(ctx context.Context, q ChatQuery) (ChatPreview, error) {
	return a.ReceiveChatPreview(ctx, q.Session, q.Intake, func() (ChatQuery, error) { return q, nil })
}

// BeginChatBody 在开始读取原句前消费许可。空预览号只准首次预览，非空仅供交回原句确认。
// 不持锁等待客户端，交回后还要重建并比较整份预览。
func (a *App) BeginChatBody(ctx context.Context, session, intake, seal string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.canChat(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s, err := a.policy.Status()
	if err != nil {
		return permissionError(err)
	}
	current := a.chatSession(s, session)
	if current.Store == "" || current.Read == "" {
		return ErrDenied
	}
	if seal != "" {
		return permissionError(a.policy.ReceiveChatConfirmation(intake, session, seal))
	}
	release, err := a.policy.Acquire(ctx, policy.Access{Grant: intake, Source: "chat", Collection: "offline", Action: policy.Collect, Record: session})
	if err != nil {
		return permissionError(err)
	}
	release()
	return nil
}

// ReceiveChatPreview 只在本机会话和接收许可均有效时调用 read，读取后复核身份，不缓存正文。
func (a *App) ReceiveChatPreview(ctx context.Context, session, intake string, read func() (ChatQuery, error)) (ChatPreview, error) {
	if err := a.BeginChatBody(ctx, session, intake, ""); err != nil {
		return ChatPreview{}, err
	}
	q, err := read()
	if err != nil {
		return ChatPreview{}, err
	}
	if q.Session != session || q.Intake != intake {
		return ChatPreview{}, ErrDenied
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	v, _, _, err := a.previewChat(ctx, q, nil)
	if err != nil {
		return ChatPreview{}, err
	}
	if err = a.policy.BindChatSeal(intake, session, v.Head, v.Ticket.Seal); err != nil {
		return ChatPreview{}, permissionError(err)
	}
	return v, nil
}

func (a *App) previewChat(ctx context.Context, q ChatQuery, ticket *policy.PreviewSeal) (v ChatPreview, req model.Request, plan policy.ModelPlan, err error) {
	if err = a.canChat(); err != nil {
		return
	}
	if _, e := a.policy.Selection(q.Intake); e != nil {
		err = permissionError(e)
		return
	}
	s, e := a.policy.Status()
	if e != nil {
		err = permissionError(e)
		return
	}
	jobs, e := a.chatRecords(ctx, q.Session)
	if e != nil {
		err = e
		return
	}
	r, e := a.resolveModel(q.Step == policy.Understand, false)
	if e != nil {
		err = modelError(e)
		return
	}
	q.History = slices.Clone(q.History)
	req, err = a.chatRequest(ctx, q, a.chatSession(s, q.Session), jobs, r, "")
	if err != nil {
		return
	}
	plan, e = req.Plan()
	if e != nil {
		err = chatError(e)
		return
	}
	seal, e := a.policy.PreviewChat(ctx, s.Head, plan, ticket)
	if e != nil {
		err = permissionError(e)
		return
	}
	if _, e = a.chatUsage(ctx, r); e != nil {
		err = e
		return
	}
	prev, e := req.Previous(ctx, a.data)
	if e != nil {
		err = modelError(e)
		return
	}
	if !prev.Pending {
		prev.Pending, err = a.chatPending(ctx, plan.Step(), plan.Evidence()[0])
		if err != nil {
			return
		}
	}
	v = ChatPreview{Step: plan.Step(), Stream: req.Stream, Template: req.Dialogue.Template, Head: s.Head, Scope: plan.Digest(), Ticket: seal, Recipient: r, Messages: slices.Clone(req.Dialogue.Messages), Pending: prev.Pending, Retry: prev.Retry, query: q}
	return
}

// SubmitChat 在保存许可内固定输入，签收完成后才通知后台。丢回执时重交原命令不会产生下一轮。
func (a *App) SubmitChat(ctx context.Context, c ChatSubmission) (ModelJob, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.canChat(); err != nil {
		return ModelJob{}, err
	}
	if a.mode() == "local" || a.protocol() != c.Stage || c.Charge != (a.service != nil) {
		return ModelJob{}, ErrDenied
	}
	id := policy.OfflineJob(c.ExpectedIdentity, c.RequestKey)
	if id == "" || !c.Dispatch || !digestID.MatchString(c.Scope) {
		return ModelJob{}, ErrInvalid
	}
	cmd := chatDigest(c)
	if r, err := a.readChatJob(id); err == nil {
		if r.Command != cmd {
			return ModelJob{}, ErrConflict
		}
		s, e := a.policy.Status()
		if e != nil || r.Recipient.Mode != a.mode() || a.chatSession(s, r.Session).Read == "" {
			return ModelJob{}, ErrDenied
		}
		return r.Job.forView(), nil
	} else if !errors.Is(err, ErrNotFound) {
		return ModelJob{}, err
	}
	v, req, plan, err := a.previewChat(ctx, c.ChatQuery, &c.Ticket)
	if err != nil {
		return ModelJob{}, err
	}
	if c.Scope != v.Scope || v.Pending || v.Retry != c.Retry {
		return ModelJob{}, ErrConflict
	}
	result, err := req.ResultKey()
	if err != nil {
		return ModelJob{}, modelError(err)
	}
	cause := c.command(policy.Offline)
	cause.Retry = c.Retry
	var grant policy.Receipt
	var fresh bool
	if a.service != nil {
		cause.Action = policy.Outbound
		grant, fresh, err = a.policy.ApproveLive(ctx, cause, plan, v.Scope, c.Ticket, c.Stage, c.Charge)
	} else if a.trial != nil {
		grant, fresh, err = a.policy.ApproveIsolated(ctx, cause, plan, v.Scope, c.Ticket, c.Stage)
	} else {
		grant, fresh, err = a.policy.ApproveOffline(ctx, cause, plan, v.Scope, c.Ticket)
	}
	if err != nil {
		return ModelJob{}, permissionError(err)
	}
	// 已见批准但查不到签收时不能补派发。可能在落盘前中断，需重新预览。
	if !fresh || grant.Revoked {
		return ModelJob{}, ErrConflict
	}
	msg := chat.Record{Session: c.Session, Turn: chat.Turn{Job: id, Input: c.Input}}
	if err = msg.Save(ctx, a.data, a.policy, req.Dialogue.Store); err != nil {
		return ModelJob{}, chatError(err)
	}
	rec := chatRecord{
		Job:     ModelJob{ID: id, Approval: grant.ID, Model: v.Recipient.Profile.Name, Custom: v.Recipient.Profile.Custom, Created: time.Now().UTC()},
		Session: c.Session, Subject: c.Subject, Read: req.Dialogue.Read, Store: req.Dialogue.Store, Recipient: v.Recipient, Step: plan.Step(), Stream: req.Stream, Seq: c.Revision + 1,
		Schema: 1, Intake: c.Intake, Evidence: plan.Evidence()[0], Command: cmd, Input: c.Input.Digest(), Scope: v.Scope, Result: result}
	if rec.Step == policy.Understand && rec.Recipient.Stages() {
		rec.IntentTemplate = v.Template
	}
	saved, err := a.saveChatJob(rec, "queued")
	if err != nil {
		return ModelJob{}, err
	}
	a.policy.EndSelection(c.Intake)
	a.notifyWorker()
	return saved.Job.forView(), nil
}

// 任务已领取而尝试记录缺失时无法证明未发。换会话仍要核对，其他问题可继续。
func (a *App) chatPending(ctx context.Context, step, evidence string) (bool, error) {
	list, err := a.chatRecords(ctx, "")
	if err != nil {
		return false, err
	}
	for _, r := range list {
		if r.Recipient.Mode == a.mode() && r.Job.State == "paused" && r.Step == step && r.Evidence == evidence {
			return true, nil
		}
	}
	return false, nil
}
