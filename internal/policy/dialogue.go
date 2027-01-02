package policy

import (
	"context"
	"encoding/json/v2"
	"strings"
	"unicode/utf8"
)

// Message 是一条用于预览和按顺序批准的完整文本。业务所有者决定角色。
type Message struct {
	// Role 限固定指令、用户和助手。指令只能在首位。
	Role string `json:"role"`
	// Content 为实际发送的文字，不作裁剪或模板展开。
	Content string `json:"content"`
}

// ChatStore 返回该会话当前的保存许可，空值禁止追加。
func (s Status) ChatStore(session string) string { return s.chatStores[session] }

// ChatIn 只核实该模式下确有此会话，另需按用途核对读写许可。
func (s Status) ChatIn(session, mode string) bool {
	current, ok := s.chatModes[session]
	return ok && current == mode
}

// ChatSessions 返回已建本机会话的标识，不授予消息读权。
func (s Status) ChatSessions() []string {
	var ids []string
	for id := range s.chatStores {
		ids = append(ids, id)
	}
	return ids
}

// Ask 标识普通问答。与笔记选材的模板和许可不互换。
const Ask = "chat.ask"

// Understand 只允许用当前用户原句建议词典操作，不能带上文。
const Understand = "dictionary.intent"

// IntentV2 仅用于核对升级前已签收的协议意图，原指令和批准摘要必须一致。
const IntentV2 = "intent-v2"

// ToolsV1 仅用于重建旧版签收的工具请求，不改变原任务的正文和结果键。
const ToolsV1 = "dictionary-tools-v1"

// ToolsV2 只为本轮词典请求提供两个受限工具。模型也可返回纯文本澄清。
const ToolsV2 = "dictionary-tools-v2"

// DictionaryTools 只识别已发布的单句工具模板，不能由返回内容猜测工具权限。
func DictionaryTools(template string) bool {
	return template == ToolsV1 || template == ToolsV2
}

// IntentV3 在协议意图中分开本句取值和本机对象定位。
const IntentV3 = "intent-v3"

// Dialogue 是由会话所有者按可读版本重建的一次输入。标识与许可只在本机核对。
type Dialogue struct {
	// Session 是本机会话号。
	Session string
	// Version 绑定提交前会话修订及本次问题。
	Version string
	// Store 是写入本轮所需的许可。
	Store string
	// Read 只准读取同一会话中的消息。
	Read string
	// Step 绑定独立用途。
	Step string
	// Template 是业务模块的固定指令版本。
	Template string
	// History 对应原完整问答的任务号，按出现顺序。
	History []string
	// Messages 为最终有序消息，首项是固定指令，末项是本轮原句。
	Messages []Message
}

type dialogueProof struct {
	session, store, read, record, question string
	tools                                  string
}

// Bind 绑定消息角色、顺序、引用、用途与接收方。仅保留摘要，禁止调用者修改底层切片影响原清单。
func (q Dialogue) Bind(recipient string) (ModelPlan, error) {
	if q.Step == Understand && (len(q.History) != 0 || q.Template != "intent-v1" && q.Template != IntentV2 && q.Template != IntentV3 && !DictionaryTools(q.Template)) {
		return ModelPlan{}, ErrDenied
	}
	if DictionaryTools(q.Template) && q.Step != Understand {
		return ModelPlan{}, ErrDenied
	}
	if (q.Step != Ask && q.Step != Understand) || q.Template == "" || !versionPattern.MatchString(q.Version) || !versionPattern.MatchString(q.Session) || !versionPattern.MatchString(recipient) || q.Store == "" || q.Read == "" || len(q.History) > 32 || len(q.Messages) != 2+2*len(q.History) {
		return ModelPlan{}, ErrDenied
	}
	seen := map[string]bool{}
	for _, id := range q.History {
		if seen[id] || !versionPattern.MatchString(id) {
			return ModelPlan{}, ErrDenied
		}
		seen[id] = true
	}
	for i, m := range q.Messages {
		role := "user"
		if i == 0 {
			role = "system"
		} else if i%2 == 0 {
			role = "assistant"
		}
		if m.Role != role || len(m.Content) > 64<<10 || !utf8.ValidString(m.Content) || strings.TrimSpace(m.Content) == "" {
			return ModelPlan{}, ErrDenied
		}
	}
	b, err := json.Marshal([]any{"offline-chat-v1", q.Step, q.Template, q.Session, q.Version, q.Store, q.Read, q.History, q.Messages})
	if err != nil {
		return ModelPlan{}, ErrDenied
	}
	template := sum([]byte(q.Step + "\x00" + q.Template + "\x00" + q.Messages[0].Content))
	// 送达不明时，换会话或更换模型仍不能绕过同一问题的未决检查。
	tools := ""
	if DictionaryTools(q.Template) {
		tools = q.Template
	}
	proof := &dialogueProof{q.Session, q.Store, q.Read, sum(b), sum([]byte(q.Messages[len(q.Messages)-1].Content)), tools}
	return ModelPlan{dialogue: proof, step: q.Step, template: template, recipient: recipient}, nil
}

// PreviewChat 只核对本次对话。查看预览不能代替本次发送批准。
func (p *Policy) PreviewChat(ctx context.Context, h Head, plan ModelPlan, previous *PreviewSeal) (PreviewSeal, error) {
	if plan.dialogue == nil {
		return PreviewSeal{}, ErrDenied
	}
	ticket, _, err := p.previewPlan(ctx, h, plan, previous)
	return ticket, err
}

func (p ModelPlan) current() bool {
	// 会话内容已冻结为不可变值。其读写许可由同一策略锁内的 Valid 核实。
	return p.dialogue != nil || p.note.current()
}

// Step 取核过的步骤名，不能由调用方另传。
func (p ModelPlan) Step() string { return p.step }

// MessagesFit 保守按 UTF-8 字节与每条角色开销核对输入容量。不能当成真实用量。
func MessagesFit(messages []Message, available int) bool {
	for _, m := range messages {
		if available < 16 || len(m.Content) > available-16 {
			return false
		}
		available -= len(m.Content) + 16
	}
	return true
}

// BindChatSeal 记录已消费的接收窗口与预览的对应关系。只有确认时才可再次传回原句核对。
func (p *Policy) BindChatSeal(grant, session string, h Head, seal string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	d, err := p.load()
	if err != nil {
		return err
	}
	w := p.collect[grant]
	if !w.used || d.revoked(grant) || !p.now().Before(w.until) || w.chatSeal != "" || p.head(d) != h || !versionPattern.MatchString(seal) {
		return ErrDenied
	}
	w.chatHead = h
	w.chatSeal = sum([]byte(session + "\x00" + seal))
	p.collect[grant] = w
	return nil
}

// ReceiveChatConfirmation 在读取确认正文前核对一次。签收仍须重新核准用途、原句、上文和模型。
func (p *Policy) ReceiveChatConfirmation(grant, session, seal string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	d, err := p.load()
	if err != nil {
		return err
	}
	w := p.collect[grant]
	if !w.used || d.revoked(grant) || !p.now().Before(w.until) || !versionPattern.MatchString(seal) || w.chatHead != p.head(d) || w.chatSeal != sum([]byte(session+"\x00"+seal)) {
		return ErrDenied
	}
	w.chatSeal = ""
	p.collect[grant] = w
	return nil
}
