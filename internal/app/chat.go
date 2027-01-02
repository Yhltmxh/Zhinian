package app

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ChatRead 明确允许在本机重开一段已保存的会话。
type ChatRead struct {
	// Decision 按当时策略修订核对本次决定。
	Decision
	// Session 不跨数据根和模式。
	Session string `json:"session"`
}

// ChatSession 列出本机会话与可撤销的许可。正式列表可附有读权的首问短句。
type ChatSession struct {
	// ID 随本机会话保存，不在不同启动模式间通用。
	ID string `json:"id"`
	// Created 用于按时间和编号区分无标题会话。
	Created time.Time `json:"created"`
	// Store 为空时不能追加消息。
	Store string `json:"store"`
	// Read 为空时不能查询消息。
	Read string `json:"read"`
	// Title 只在当前可读的正式会话列表中出现，不作为会话标识或模型输入。
	Title string `json:"title,omitzero"`
}

// Chats 只列此次运行模式的会话。缺少模型设置不影响本机访问。
type Chats struct {
	// Mode 是新建会话时必须核对的模式。旧版固定演示省略。
	Mode string `json:"mode,omitzero"`
	// Head 用于下一次保存或阅读决定。
	Head policy.Head `json:"head"`
	// Simulation 仅在显式开启离线试用时为真。
	Simulation bool `json:"simulation"`
	// Sessions 不包含已失去全部访问权的会话。
	Sessions []ChatSession `json:"sessions"`
	// 交付前沿用同一查询范围。词表选择器不会触碰首问。
	titles bool
}

// ChatStart 绑定用户看到的运行模式，省略模式只适用于旧版演示。
type ChatStart struct {
	// Decision 签发本机保存许可。
	Decision
	// Mode 必须与本次启动的模式一致。
	Mode string `json:"mode,omitzero"`
	// Open 仅用于正式首问，一次操作分别签发新会话的保存和阅读许可。
	Open bool `json:"open,omitzero"`
}

// NewChat 保留原固定演示入口，其他模式须在 StartChat 中明确指定。
func (a *App) NewChat(ctx context.Context, c Decision) (string, error) {
	return a.StartChat(ctx, ChatStart{Decision: c})
}

// StartChat 创建本机会话。只有正式首问可同时打开新会话，任何模式都不在这里派发。
func (a *App) StartChat(ctx context.Context, c ChatStart) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.canChat(); err != nil {
		return "", err
	}
	if c.Mode != a.mode() || c.Open && c.Mode != "live" {
		return "", ErrDenied
	}
	id := checksum([]byte(c.Mode + "chat-offline-v1\x00" + c.ExpectedIdentity + "\x00" + c.RequestKey))
	cmd := c.command(policy.Store)
	cmd.ChatMode = c.Mode
	cmd.Source, cmd.Collection, cmd.Records = "chat", "offline", []string{id}
	r, fresh, err := a.policy.Decide(ctx, cmd)
	if err != nil {
		return "", permissionError(err)
	}
	if r.Revoked {
		return "", ErrDenied
	}
	if c.Open {
		// 只衔接本次新签发的保存。旧请求重放、部分完成或撤销后均不能补发读权。
		if !fresh {
			return "", ErrConflict
		}
		read := Decision{ExpectedIdentity: c.ExpectedIdentity, ExpectedRevision: r.Revision,
			RequestKey: checksum([]byte("chat-open-v1\x00" + id))[:32]}
		if _, err := a.allowChatRead(ctx, ChatRead{Decision: read, Session: id}); err != nil {
			return "", err
		}
	}
	return id, nil
}

func (a *App) canChat() error {
	if a.stopped {
		return ErrStopped
	}
	if a.backup != "" {
		return ErrBackingUp
	}
	return nil
}

// AllowChatRead 单独授予会话阅读许可。不会读取或提交任何消息。
func (a *App) AllowChatRead(ctx context.Context, c ChatRead) (policy.Receipt, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.allowChatRead(ctx, c)
}

func (a *App) allowChatRead(ctx context.Context, c ChatRead) (policy.Receipt, error) {
	if err := a.canChat(); err != nil {
		return policy.Receipt{}, err
	}
	s, err := a.policy.Status()
	if err != nil {
		return policy.Receipt{}, permissionError(err)
	}
	if !s.ChatIn(c.Session, a.mode()) {
		return policy.Receipt{}, ErrDenied
	}
	cmd := c.command(policy.Read)
	cmd.Source, cmd.Collection, cmd.Records = "chat", "offline", []string{c.Session}
	r, _, err := a.policy.Decide(ctx, cmd)
	return r, permissionError(err)
}

// ListChats 只列当前模式的会话和许可，不读取问题。交付前须 ConfirmDelivery。
func (a *App) ListChats(ctx context.Context) (Chats, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.listChats(ctx, false)
}

// ChatHistory 仅供正式连续对话按读权取得首问标题。交付前须 ConfirmDelivery。
func (a *App) ChatHistory(ctx context.Context) (Chats, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.listChats(ctx, true)
}

func (a *App) listChats(ctx context.Context, titles bool) (Chats, error) {
	if a.stopped {
		return Chats{}, ErrStopped
	}
	s, err := a.policy.Status()
	if err != nil {
		return Chats{}, permissionError(err)
	}
	out := Chats{Head: s.Head, Simulation: a.imeDemo, Mode: a.mode(), titles: titles}
	if titles && out.Mode != "live" {
		return Chats{}, ErrDenied
	}
	ids := s.ChatSessions()
	slices.Sort(ids)
	for _, id := range ids {
		v := a.chatSession(s, id)
		if v.Read != "" || v.Store != "" {
			out.Sessions = append(out.Sessions, v)
		}
	}
	if titles && len(out.Sessions) > 0 {
		if err := a.chatTitles(ctx, out.Sessions); err != nil {
			return Chats{}, err
		}
	}
	return out, ctx.Err()
}

// 只扫一次任务引用。读权、模式或首问来源不匹配时绝不从别的会话或词典操作取标题。
func (a *App) chatTitles(ctx context.Context, sessions []ChatSession) error {
	visible := make(map[string]*ChatSession)
	for i := range sessions {
		if sessions[i].Read != "" {
			visible[sessions[i].ID] = &sessions[i]
		}
	}
	if len(visible) == 0 {
		return nil
	}
	rows, err := a.chatRecords(ctx, "")
	if err != nil {
		return err
	}
	for _, r := range rows {
		s := visible[r.Session]
		if s == nil || r.Step != policy.Ask || r.Recipient.Mode != "live" {
			continue
		}
		delete(visible, r.Session)
		turn, err := a.openTurn(ctx, r, s.Read)
		// 标题可缺省。单条原件失联时该会话沿用日期，不能改取第二问或阻塞独立会话。
		if errors.Is(err, ErrStorage) {
			continue
		}
		if err != nil {
			return err
		}
		title := []rune(strings.Join(strings.Fields(turn.Question), " "))
		s.Title = string(title[:min(len(title), 32)])
	}
	return nil
}

func (a *App) chatSession(s policy.Status, id string) ChatSession {
	if !s.ChatIn(id, a.mode()) {
		return ChatSession{}
	}
	return ChatSession{ID: id, Created: s.ChatCreated(id), Store: s.ChatStore(id), Read: s.ReadGrant("chat", "offline", id)}
}

// ChatEntry 由后台将本轮进度与有权打开的消息合并。只有 completed 可选为上文。
type ChatEntry struct {
	// Turn 只交付本会话的消息，失败的轮次不附回答。
	chat.Turn
	// Tools 根据本轮签收的模板标示工具范围，其他轮次和会话不继承。
	Tools bool `json:"tools,omitzero"`
	// Hint 只在意图理解完成后展示，不作为普通回答或自动执行依据。
	Hint *chat.Intent `json:"hint,omitzero"`
	// Task 是当前签收与停止依据。
	Task ModelJob `json:"task"`
	// Step 区分普通问答和不能用作上文的记录。
	Step string `json:"step"`
	// Streaming 只提示页面当前轮次可以另查临时进度，消息本身不含残篇。
	Streaming bool `json:"streaming,omitzero"`
	// Recipient 是 ForHistory 生成的展示副本。旧演示的服务商、账号或模型名可能隐藏，不能据此还原批准指纹。
	Recipient model.Recipient `json:"recipient"`
}

// ChatView 按会话重建。版本仅计算已签收输入，用量从当前尝试另查。
type ChatView struct {
	// Edits 仅提示页面按本会话另查已签收的待办，缺省不预取词典。
	Edits bool `json:"edits,omitzero"`
	// Head 在交付时与当前权限核对。
	Head policy.Head `json:"head"`
	// Session 与选择会话时一致。
	Session ChatSession `json:"session"`
	// Revision 为已签收的轮数，首问传零。
	Revision uint64 `json:"revision"`
	// Turns 按签收先后排列。
	Turns []ChatEntry `json:"turns"`
	// Usage 只统计本会话各轮。空回执不能解释为已知零。
	Usage model.Report `json:"usage"`
}

// ChatTurns 查询已签收的轮次，不会继续或重发。展示前须 ConfirmDelivery。
func (a *App) ChatTurns(ctx context.Context, id string) (ChatView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.chatTurns(ctx, id)
}

func (a *App) chatTurns(ctx context.Context, id string) (ChatView, error) {
	if a.stopped {
		return ChatView{}, ErrStopped
	}
	s, err := a.policy.Status()
	if err != nil {
		return ChatView{}, permissionError(err)
	}
	session := a.chatSession(s, id)
	if session.Read == "" {
		return ChatView{}, ErrDenied
	}
	jobs, err := a.chatRecords(ctx, id)
	if err != nil {
		return ChatView{}, err
	}
	usage, err := a.sessionUsage(ctx, jobs)
	if err != nil {
		return ChatView{}, err
	}
	out := ChatView{Head: s.Head, Session: session, Revision: uint64(len(jobs))}
	// 只查当前会话的签收标记，不读词典正文。标记异常时留给待办入口按原规则核对。
	_, marker := a.data.ReadSnapshot("identity", "edit-"+id)
	out.Edits = !errors.Is(marker, os.ErrNotExist)
	selected := make(map[string]bool, len(jobs))
	for _, r := range jobs {
		if r.Recipient.Mode != a.mode() {
			return ChatView{}, ErrStorage
		}
		turn, err := a.openTurn(ctx, r, session.Read)
		if err != nil {
			return ChatView{}, err
		}
		selected[r.Job.ID] = true
		if r.Job.State != "completed" {
			turn.Answer = ""
		}
		entry := ChatEntry{Tools: policy.DictionaryTools(r.IntentTemplate), Turn: turn, Task: r.Job.forView(), Step: r.Step, Recipient: r.Recipient.ForHistory()}
		entry.Streaming = r.Stream && r.Job.State == "running" && !r.Job.Cancelled
		if r.Step == policy.Understand && r.Job.State == "completed" {
			proposal, e := r.intent(turn)
			if e != nil {
				return ChatView{}, ErrStorage
			}
			entry.Hint = &proposal
			entry.Answer = ""
		}
		out.Turns = append(out.Turns, entry)
	}
	out.Usage = usage.ForJobs(selected)
	return out, ctx.Err()
}

// 按原签收的模板复核，不能根据当前设置或返回内容猜测所用协议。
func (r chatRecord) intent(t chat.Turn) (chat.Intent, error) {
	if r.Step != policy.Understand || t.Job != r.Job.ID {
		return chat.Intent{}, ErrInvalid
	}
	if policy.DictionaryTools(r.IntentTemplate) {
		if r.IntentTemplate == policy.ToolsV2 {
			if text, ok := chat.ToolExplanation(t.Answer); ok {
				return chat.Intent{Action: "message", Value: text}, nil
			}
		}
		op, err := chat.VerifyTool(t.Question, t.Answer)
		if err != nil {
			return chat.Intent{}, err
		}
		name := "dictionary_query"
		if op.Change.Action != "" {
			name = "dictionary_update"
		}
		return chat.Intent{Action: "tool", Value: name}, nil
	}
	if r.Recipient.Stages() {
		return chat.VerifyObjectIntent(t.Question, t.Answer)
	}
	return chat.VerifyIntent(t.Question, t.Answer)
}

func (a *App) openTurn(ctx context.Context, r chatRecord, read string) (chat.Turn, error) {
	t, err := chat.Load(ctx, a.data, a.policy, read, r.Session, r.Job.ID)
	if err != nil {
		return chat.Turn{}, chatError(err)
	}
	if t.Input.Digest() != r.Input {
		return chat.Turn{}, ErrStorage
	}
	if r.Job.State == "completed" {
		o, err := model.Lookup(a.data, r.Job.ID, r.Job.Approval, r.Result)
		if err != nil || !o.Matches(t.Answer) {
			return chat.Turn{}, ErrStorage
		}
	}
	return t, nil
}

func chatDigest(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return checksum(b)
}

func chatError(err error) error {
	switch {
	case errors.Is(err, chat.ErrInput):
		return ErrInvalid
	case errors.Is(err, chat.ErrLength), errors.Is(err, model.ErrLength):
		return ErrChatLength
	case errors.Is(err, model.ErrPending):
		return ErrConflict
	case errors.Is(err, model.ErrStorage), errors.Is(err, model.ErrInvalid), errors.Is(err, model.ErrConflict):
		return modelError(err)
	default:
		return permissionError(err)
	}
}

// ErrChatLength 表示对话或笔记请求超限，须由用户缩小选材或调整输出上限。
var ErrChatLength = errors.New("请减少输入或降低单次输出上限")

// AllowChatInput 在当前进程内允许本机临时接收本会话的一条原句。
// 预览领取一次，到期、重启或撤销后不能再提交。不会记录原句或派发。
func (a *App) AllowChatInput(ctx context.Context, c ChatRead) (policy.Receipt, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.canChat(); err != nil {
		return policy.Receipt{}, err
	}
	s, err := a.policy.Status()
	if err != nil {
		return policy.Receipt{}, permissionError(err)
	}
	session := a.chatSession(s, c.Session)
	if session.Read == "" || session.Store == "" {
		return policy.Receipt{}, ErrDenied
	}
	cmd := c.command(policy.Collect)
	cmd.Source, cmd.Collection, cmd.Records = "chat", "offline", []string{c.Session}
	r, _, err := a.policy.Decide(ctx, cmd)
	return r, permissionError(err)
}
