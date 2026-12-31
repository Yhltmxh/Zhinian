package model

import (
	"context"
	"encoding/json/v2"
	"slices"
	"sync"
	"unicode/utf8"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// Request 只接受一种获准的离线输入。笔记调用者须固定原件直至 Call 返回。
type Request struct {
	// Job 是已签收的任务号。
	Job string
	// Approval 是本次单独授予的离线派发决定。
	Approval string
	// Recipient 固定排队时核准的服务、账号和选项。
	Recipient Recipient
	// Proof 只在本次持有原件期间有效。
	Proof policy.NoteProof
	// Template 由业务模块提供，不接收页面指令。
	Template policy.WordTemplate
	// Fields 只含有序选择的原文，不能附带其他上下文。
	Fields []policy.Fragment
	// Dialogue 非空时只核对有序会话输入，不能同时提供笔记模板或字段。
	Dialogue *policy.Dialogue
	// loopback 限包内的隔离协议试验，应用层和工作台都不能切换。
	loopback bool
}

// 这是词条离线替身可见的全部载荷，批准号、路径、设置和任务元数据不在其中。
type payload struct {
	// Template 为固定步骤和指令，跟字段数据分开。
	Template policy.WordTemplate `json:"template"`
	// Fields 只使用本批编号。
	Fields []policy.Fragment `json:"fields"`
}

func (q Request) freeze() (policy.ModelPlan, string, error) {
	if !q.Recipient.Profile.valid() || q.Recipient.Revision == 0 {
		return policy.ModelPlan{}, "", ErrInvalid
	}
	if q.Dialogue != nil {
		if q.Fields != nil || q.Template != (policy.WordTemplate{}) || !q.Proof.Empty() {
			return policy.ModelPlan{}, "", ErrInvalid
		}
		x := *q.Dialogue
		if x.Step == policy.Ask && q.Recipient.Override {
			return policy.ModelPlan{}, "", ErrInvalid
		}
		x.Messages = slices.Clone(x.Messages)
		x.History = slices.Clone(x.History)
		plan, err := x.Bind(q.Recipient.Fingerprint())
		if err != nil {
			return policy.ModelPlan{}, "", err
		}
		return q.freezeMessages(plan, x.Messages)
	}
	q.Fields = slices.Clone(q.Fields)
	plan, err := q.Proof.Bind(q.Fields, q.Template, q.Recipient.Fingerprint())
	if err != nil {
		return policy.ModelPlan{}, "", err
	}
	if q.loopback {
		fields, err := json.Marshal(q.Fields)
		if err != nil {
			return policy.ModelPlan{}, "", ErrInvalid
		}
		return q.freezeMessages(plan, []policy.Message{
			{Role: "system", Content: q.Template.Instruction},
			{Role: "user", Content: string(fields)},
		})
	}
	b, err := json.Marshal(payload{q.Template, q.Fields})
	if err != nil || len(b) > 256<<10 {
		return policy.ModelPlan{}, "", ErrInvalid
	}
	return plan, string(b), nil
}

// ResultKey 核准全部实参后按实际选项和证据版本查复用。改回同一配置仍须另验当前授权。
func (q Request) ResultKey() (string, error) {
	plan, body, err := q.freeze()
	if err != nil {
		return "", err
	}
	return resultKey(plan, q.Recipient.Profile, body)
}

func resultKey(plan policy.ModelPlan, p Profile, body string) (string, error) {
	// 问答按实际会话和轮次复用回执。两个独立提问即使文字相同，也不能复用回答。
	var key []any
	if plan.Step() == policy.Ask || plan.Step() == policy.Understand {
		key = []any{"offline-chat-v1", plan.Digest(), body}
	} else {
		key = []any{"offline-words-v1", p, plan.Evidence(), body}
	}
	b, err := json.Marshal(key)
	if err != nil {
		return "", ErrInvalid
	}
	return hashBytes(b), nil
}

// Reply 是单次离线替身的回应。禁止放置实际凭据或真实平台报文。
type Reply struct {
	// Finish 仅 stop 表示完整，limit 和 refused 是明确拒绝，timeout 不能证明送达。
	Finish string
	// Content 只允许随程序提供的固定模拟回答，按指纹续验。
	Content string
	// Usage 是合成回执的用量子对象，不保存原文。
	Usage string
}

// Transfer 在短锁内同步接管一次不可变请求。返回的等待函数和迟到用量回调只能在锁外调用。
// 接收方只可用离线替身。回调由本次尝试绑定，不能自行指定任务或覆盖结果。
type Transfer func(Recipient, string, func(string) error) func(context.Context) Reply

// Wait 在提交锁和原件保护释放后执行。重复查询同一返回值，不再次请求。
type Wait func(context.Context) (Outcome, error)

// Outcome 是本机可核实的传输结果。仅凭送达成功不能交付候选。
type Outcome struct {
	// State 区分未发、送达不明、完整回答和明确失败。
	State string
	// Result 是调用前确定的业务复用键。
	Result string
	answer string
}

// Matches 从随程序提供的固定离线样本找回原字节。样本变了就停下，不能拿新回答顶替。
func (o Outcome) Matches(content string) bool {
	return o.State == received && o.answer == hashBytes([]byte(content))
}

func (a attempt) outcome() Outcome {
	return Outcome{State: a.State, Result: a.Intent.Result, answer: a.Answer}
}

// Call 只同步移交已批准的一次离线请求。返回前登记尝试并落稳发送意图。
// 错误可能发生在登记之后，需按原任务查账，禁止更换键或接收方重发。
func Call(ctx context.Context, d *local.Data, p *policy.Policy, q Request, send Transfer) (Wait, error) {
	return call(ctx, d, p, q, send, nil)
}

// checkpoint 仅供离线测试在已落稳的两个边界中断，不能替代交接复核。
func call(ctx context.Context, d *local.Data, p *policy.Policy, q Request, send Transfer, checkpoint func(string)) (Wait, error) {
	if send == nil || p == nil || !p.BoundTo(d) {
		return nil, ErrInvalid
	}
	plan, body, err := q.freeze()
	if err != nil {
		return nil, err
	}
	result, err := resultKey(plan, q.Recipient.Profile, body)
	if err != nil {
		return nil, err
	}
	c := intent{Job: q.Job, Step: plan.Step(), Scope: plan.Digest(), Approval: q.Approval, Recipient: q.Recipient.Fingerprint(), Model: q.Recipient.Profile.Name, Service: q.Recipient.service(), Request: hashBytes([]byte(body)), Result: result, Evidence: plan.Evidence()}
	grant, release, err := p.AcquireOffline(ctx, q.Approval, plan)
	if err != nil {
		return nil, err
	}
	release()
	// 模型名来自与批准指纹逐字节核对过的接收方，不能另传一个报表名。
	c.Retry = grant.Retry
	approved := permission{grant.Job, grant.Approval, grant.Step, grant.Scope, grant.Recipient, q.Recipient.Profile.Name, grant.Retry}
	a, fresh, err := prepare(ctx, d, c, approved)
	if err != nil {
		return nil, err
	}
	if !fresh {
		return nil, ErrConflict
	}
	if checkpoint != nil {
		checkpoint(prepared)
	}
	a.State = sending
	a, err = updateAttempt(d, a)
	if err != nil {
		return nil, err
	}
	if checkpoint != nil {
		checkpoint(sending)
	}
	work, err := handoff(ctx, d, p, plan, a, q.Recipient, body, send)
	if err != nil {
		// 只有刚写入意图、尚未离开本次调用且明确没有进入传输函数，才有未发证据。
		if abort := abortBeforeTransfer(d, a); abort != nil {
			return nil, abort
		}
		return nil, err
	}
	var once sync.Once
	var out Outcome
	var failure error
	return func(wait context.Context) (Outcome, error) {
		once.Do(func() {
			var reply Reply
			if work != nil {
				reply = work(wait)
			}
			out, failure = receive(d, a, reply)
		})
		return out, failure
	}, nil
}

func handoff(ctx context.Context, d *local.Data, p *policy.Policy, plan policy.ModelPlan, a attempt, r Recipient, body string, send Transfer) (func(context.Context) Reply, error) {
	g, release, err := p.AcquireOffline(ctx, a.Intent.Approval, plan)
	if err != nil {
		return nil, err
	}
	defer release()
	saved, err := readAttempt(d, a.ID)
	if err != nil {
		return nil, err
	}
	c := a.Intent
	if saved.revision != a.revision || saved.State != sending || !saved.Intent.same(c) || g.Retry != c.Retry || g.Job != c.Job || g.Scope != c.Scope || g.Step != c.Step || g.Recipient != r.Fingerprint() || c.Request != hashBytes([]byte(body)) || !g.Current() {
		return nil, ErrConflict
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return send(r, body, func(raw string) error { return supplement(d, c, []byte(raw)) }), nil
}

// 发送意图已经落盘，恢复代码没有这份现场证据。禁止从其他入口回退状态。
func abortBeforeTransfer(d *local.Data, a attempt) error {
	lock := d.CommitLock()
	lock.Lock()
	defer lock.Unlock()
	stored, err := readAttempt(d, a.ID)
	if err != nil {
		return err
	}
	if stored.revision != a.revision || stored.State != sending || !stored.Intent.same(a.Intent) {
		return ErrConflict
	}
	stored.State = notSent
	_, err = writeAttempt(d, stored)
	return err
}

func receive(d *local.Data, a attempt, r Reply) (Outcome, error) {
	// 替身可能先交付用量，等待期间不持锁。以最新读数合并，不能让先到回执冲掉主响应。
	u := usageOf([]byte(r.Usage))
	lock := d.CommitLock()
	lock.Lock()
	defer lock.Unlock()
	stored, err := readAttempt(d, a.ID)
	if err != nil {
		return Outcome{}, err
	}
	if !stored.Intent.same(a.Intent) || stored.State != sending {
		return Outcome{}, ErrConflict
	}
	a = stored
	u = a.usage().merge(u)
	a.Tokens = &u
	switch r.Finish {
	case "stop":
		if len(r.Content) > 64<<10 || !utf8.ValidString(r.Content) {
			a.State = invalid
			break
		}
		a.State, a.Answer = received, hashBytes([]byte(r.Content))
	case "limit":
		a.State = limited
	case "refused":
		a.State = rejected
	case "length", "malformed":
		a.State = invalid
	default:
		a.State = unknown
	}
	saved, err := writeAttempt(d, a)
	if err != nil {
		return Outcome{}, err
	}
	return saved.outcome(), nil
}

// Fixed 只在隔离试用时模拟一次完整接收。无地址解析、外部进程或网络连接。
func Fixed(content string) Transfer {
	return func(Recipient, string, func(string) error) func(context.Context) Reply {
		return func(context.Context) Reply {
			return Reply{Finish: "stop", Content: content, Usage: `{"prompt_tokens":120,"completion_tokens":30}`}
		}
	}
}
