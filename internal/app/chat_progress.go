package app

import (
	"context"
	"strings"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 与在途传输同寿命。任务锁保护 text，停止与撤销通过原传输的关闭信号即时失效。
type chatStream struct {
	done   <-chan struct{}
	record chatRecord
	text   string
}

// ChatProgress 只供原会话显示。临时片段与已落盘回答互斥，不参与保存或上文选择。
type ChatProgress struct {
	// Session 绑定有权读取的会话。
	Session string `json:"session"`
	// Job 对应唯一一次签收。
	Job string `json:"job"`
	// Active 表示本轮仍可显示临时正文，结束时须重查正式记录。
	Active bool `json:"active"`
	// Answer 只在本轮确已完成、已按原读权核对正式记录后返回。
	Answer string `json:"answer,omitzero"`
	// Text 是同一轮已核对的累积片段，可能尚未收到首字。
	Text     string `json:"text"`
	head     policy.Head
	original string
}

// ChatProgress 核对本轮的显示内容，不创建尝试。交付前须复核读权和在途片段的暂存许可。
func (a *App) ChatProgress(ctx context.Context, session, job string) (ChatProgress, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.chatProgress(ctx, session, job)
}

// 只查在途轮次与批准，不为每段文字读取整个会话的历史和用量。调用者持任务锁。
func (a *App) chatProgress(ctx context.Context, session, job string) (ChatProgress, error) {
	if a.stopped || a.mode() != "live" || !digestID.MatchString(session) || !digestID.MatchString(job) {
		return ChatProgress{}, ErrDenied
	}
	if err := ctx.Err(); err != nil {
		return ChatProgress{}, err
	}
	s, err := a.policy.Status()
	if err != nil {
		return ChatProgress{}, permissionError(err)
	}
	current := a.chatSession(s, session)
	if current.Read == "" {
		return ChatProgress{}, ErrDenied
	}
	out := ChatProgress{Session: session, Job: job, head: s.Head}
	r, err := a.readChatJob(job)
	if err != nil || r.Session != session || !r.Stream || r.Recipient.Mode != "live" || current.Store != r.Store || current.Read != r.Read {
		return ChatProgress{}, ErrDenied
	}
	// 进度可能先于整段会话读到终态。只用正式记录接替临时文字，避免交接闪空或保留已撤销的片段。
	if r.Job.State == "completed" {
		t, err := a.openTurn(ctx, r, current.Read)
		if err != nil {
			return ChatProgress{}, err
		}
		out.Answer = t.Answer
		return out, ctx.Err()
	}
	stream := a.inFlight.stream
	if stream == nil || stream.record != r || r.Job.State != "running" || r.Job.Cancelled {
		return out, nil
	}
	if !s.CanStage(r.Job.Approval, r.Scope) || s.ResponseDeadline(r.Job.Approval, job) == 0 {
		return ChatProgress{}, ErrDenied
	}
	select {
	case <-stream.done:
		return out, nil
	default:
	}
	out.Active, out.Text, out.original = true, stream.text, stream.text
	return out, ctx.Err()
}

// 编码期间只允许同一轮继续追加。拒绝被替换的前缀、撤销后的旧片段和跨轮交付。
func (a *App) confirmChatProgress(ctx context.Context, v ChatProgress) error {
	now, err := a.chatProgress(ctx, v.Session, v.Job)
	if err != nil {
		return err
	}
	if now.head != v.head || now.Active != v.Active || now.Answer != v.Answer || v.original != v.Text || !strings.HasPrefix(now.Text, v.Text) {
		return ErrConflict
	}
	return ctx.Err()
}
