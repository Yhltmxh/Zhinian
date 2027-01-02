package model

import (
	"context"
	"encoding/json/v2"
	"errors"
	"slices"
	"sync"
	"unicode/utf8"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// Request 只接受一种按用途批准的输入。笔记调用者须固定原件直至 Call 返回。
type Request struct {
	// Job 是已签收的任务号。
	Job string
	// Approval 是本次单独授予的派发决定。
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
	// Stream 仅允许正式 DeepSeek 普通问答，随请求字节一并批准。
	Stream bool
	// Progress 在提交锁外接收截至当前的临时正文，不能作为完整回执使用。
	Progress func(string) `json:"-"`
	// CheckTurn 由已有本机消息的会话绑定。接管和交付时持提交锁复核原输入与选中上文。
	// 只核实本机原件，不代替模型入口对批准字节、许可或尝试的核对。
	CheckTurn func() bool `json:"-"`
	// Available 只核实原任务有正式结果或仍可按原权利续验暂存，不交付业务内容。
	// 回调在提交锁内运行，只能查询原记录，不能申请权限或再次获取提交锁。
	Available func(ResponseRef, Outcome) bool `json:"-"`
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
	if !q.Recipient.Valid() || q.loopback && q.Recipient.Mode != "" {
		return policy.ModelPlan{}, "", ErrInvalid
	}
	if q.Stream && (q.Dialogue == nil || q.Dialogue.Step != policy.Ask || q.Recipient.Mode != "live" || !q.Recipient.Profile.DeepSeek()) || q.Progress != nil && !q.Stream {
		return policy.ModelPlan{}, "", ErrInvalid
	}
	if q.Dialogue != nil {
		if q.Fields != nil || q.Template != (policy.WordTemplate{}) || !q.Proof.Empty() {
			return policy.ModelPlan{}, "", ErrInvalid
		}
		x := *q.Dialogue
		if policy.DictionaryTools(x.Template) && (!q.Recipient.Stages() || !q.Recipient.Profile.DeepSeek() || x.Step != policy.Understand) {
			return policy.ModelPlan{}, "", ErrInvalid
		}
		if q.Recipient.Mode != "" && (x.Step == policy.Ask && x.Template != "ask-v1" || x.Step == policy.Understand && x.Template != policy.IntentV2 && x.Template != policy.IntentV3 && !policy.DictionaryTools(x.Template)) {
			return policy.ModelPlan{}, "", ErrInvalid
		}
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
	if q.Recipient.Mode != "" && (q.Template.Step != "dictionary.suggest" || q.Template.Version != "2") {
		return policy.ModelPlan{}, "", ErrInvalid
	}
	if q.loopback || q.Recipient.Mode != "" {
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

// Plan 只返回按实际协议编码后冻结的清单。业务层不接收认证头或自行编码待发报文。
func (q Request) Plan() (policy.ModelPlan, error) {
	plan, _, err := q.freeze()
	return plan, err
}

// ResultKey 核准全部实参后按实际选项和证据版本查复用。改回同一配置仍须另验当前授权。
func (q Request) ResultKey() (string, error) {
	plan, body, err := q.freeze()
	if err != nil {
		return "", err
	}
	return q.resultKey(plan, body)
}

func (q Request) resultKey(plan policy.ModelPlan, body string) (string, error) {
	// 问答按实际会话和轮次复用回执。两个独立提问即使文字相同，也不能复用回答。
	var key []any
	if q.Recipient.Mode != "" && plan.Step() == "dictionary.suggest" {
		// 接收端重启不改变同一模型和同版字段的业务结果，凭据和用途变更则不得借用。
		key = []any{"deepseek-words-v1", q.Recipient.Mode, q.Recipient.Profile, q.Recipient.KeyVersion, plan.Evidence(), q.Template, body}
	} else if plan.Step() == policy.Ask || plan.Step() == policy.Understand {
		key = []any{"offline-chat-v1", plan.Digest(), body}
	} else {
		// 协议请求只有指令和编号字段，不能从正文恢复模板用途与版本。
		if q.loopback {
			key = []any{"loopback-words-v1", q.Recipient.Profile, plan.Evidence(), q.Template, body}
		} else {
			key = []any{"offline-words-v1", q.Recipient.Profile, plan.Evidence(), body}
		}
	}
	b, err := json.Marshal(key)
	if err != nil {
		return "", ErrInvalid
	}
	return hashBytes(b), nil
}

// Reply 是单次传输的最小回应。原始协议报文和凭据不得传给业务层。
type Reply struct {
	// 除隔离程序约定的数字编号外，服务端标识只保留摘要，原因只允许本机枚举。
	responseID, requestID, requestNumber, reason string
	// Finish 仅 stop 表示完整，limit 和 refused 是明确拒绝，timeout 不能证明送达。
	Finish string
	// Content 限固定样本或协议核实过的单条文本。
	Content string
	// Usage 是回执的用量子对象，不保存原文。
	Usage string
}

// Transport 只允许本包提供的传输。先核对实际目的地，接管后才在锁外处理等待和迟到用量。
type Transport interface {
	destination(Profile) (string, bool)
	accept(delivery) func(context.Context) Reply
}

type delivery struct {
	// credential 只交给绑定的单次 HTTPS 传输，固定回答永远得不到此字段。
	credential string
	recipient  Recipient
	body       string
	stream     bool
	tools      bool
	progress   func(string)
	late       func(string) error
}

// Transfer 仅作进程内离线替身。回调由本次尝试绑定，不能自行指定任务或覆盖结果。
type Transfer func(Recipient, string, func(string) error) func(context.Context) Reply

func (f Transfer) destination(Profile) (string, bool) { return "", f != nil }
func (f Transfer) accept(v delivery) func(context.Context) Reply {
	return f(v.recipient, v.body, v.late)
}

// 即使预览字节和模型设置完全相同，正式端、试验端与进程内固定回答也不能相互代发。
func matchesTransport(send Transport, loopback bool, r Recipient) bool {
	if send == nil {
		return false
	}
	target, valid := send.destination(r.Profile)
	if r.Mode == "live" {
		_, official := send.(*Official)
		return official && !loopback && valid && target == r.Profile.Endpoint && r.Profile.Service() && r.Target == ""
	}
	if r.Mode != "" {
		_, isTrial := send.(*Trial)
		return r.Mode == "isolated" && isTrial && valid && r.Target == target
	}
	if loopback {
		return valid && target != "" && target == r.Profile.Endpoint
	}
	return valid && target == ""
}

// Wait 在提交锁和原件保护释放后执行。协议请求的等待上下文只控制网络传输。
// 重复查询同一返回值，不再次请求。
type Wait func(context.Context) (Outcome, error)

// Outcome 是本机可核实的传输结果。仅凭送达成功不能交付候选。
type Outcome struct {
	// State 区分未发、送达不明、完整回答和明确失败。
	State string
	// Result 是调用前确定的业务复用键。
	Result string
	// Staged 只说明该尝试尚有暂存。业务使用时仍须通过 ReadResponse。
	Staged bool
	// NeedsCheck 仅请原任务核对正式结果，不允许再取得暂存正文。
	NeedsCheck bool
	// CleanupPending 仅在本次恢复发现未发布临时件无法安全清理时为真，不改变送达和用量。
	CleanupPending bool
	answer, scope  string
}

// Matches 只核对完整回答的摘要。调用方须从固定样本或原尝试的授权暂存取得字节。
func (o Outcome) Matches(content string) bool {
	return o.State == received && o.answer == hashBytes([]byte(content))
}

func (a attempt) outcome() Outcome {
	return Outcome{State: a.State, Result: a.Intent.Result, Staged: a.Response != "", NeedsCheck: a.NeedsCheck, answer: a.Answer, scope: a.Intent.Scope}
}

// Call 只同步移交已批准的一次请求。返回前登记尝试并落稳发送意图。
// 协议请求须维持任务上下文至回执落稳。错误后按原任务查账，禁止更换键或接收方重发。
func Call(ctx context.Context, d *local.Data, p *policy.Policy, q Request, send Transport) (Wait, error) {
	return call(ctx, d, p, q, send, nil)
}

// checkpoint 仅供离线测试定位登记、发送意图和取得完整回执的边界，不能替代交接复核。
func call(ctx context.Context, d *local.Data, p *policy.Policy, q Request, send Transport, checkpoint func(string)) (Wait, error) {
	if !matchesTransport(send, q.loopback, q.Recipient) || p == nil || !p.BoundTo(d) {
		return nil, ErrInvalid
	}
	plan, body, err := q.freeze()
	if err != nil {
		return nil, err
	}
	result, err := q.resultKey(plan, body)
	if err != nil {
		return nil, err
	}
	c := intent{Mode: q.Recipient.Mode, Loopback: q.loopback || q.Recipient.Mode == "isolated", Job: q.Job, Step: plan.Step(), Scope: plan.Digest(), Approval: q.Approval, Recipient: q.Recipient.Fingerprint(), Model: q.Recipient.Profile.Name, Custom: q.Recipient.Profile.Custom, Service: q.Recipient.service(), Request: hashBytes([]byte(body)), Result: result, Evidence: plan.Evidence()}
	grant, release, err := p.AcquireTransfer(ctx, q.Approval, plan)
	if err != nil {
		return nil, err
	}
	release()
	// 模型名来自与批准指纹逐字节核对过的接收方，不能另传一个报表名。
	c.Retry = grant.Retry
	approved := permission{grant.Job, grant.Approval, grant.Step, grant.Scope, grant.Recipient, q.Recipient.Profile.Name, grant.Retry}
	a, fresh, err := q.prepare(ctx, d, c, approved)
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
	work, err := q.handoff(ctx, d, p, plan, a, body, send)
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
				work = nil // 等待回执只需结果，勿让重复查询继续持有认证值。
			}
			if checkpoint != nil && reply.Finish == "stop" {
				checkpoint("reply")
			}
			// 仅撤派发可以停止等待，但不能撤回完整回答的本机处理权。
			// 会话、字段和暂存许可仍由 receive 在提交时重新核对。
			receipt := wait
			if stagedMode(a.Intent.Mode) {
				receipt = ctx
			}
			out, failure = receive(receipt, d, p, plan, a, reply)
		})
		return out, failure
	}, nil
}

func (q Request) handoff(ctx context.Context, d *local.Data, p *policy.Policy, plan policy.ModelPlan, a attempt, body string, send Transport) (func(context.Context) Reply, error) {
	r := q.Recipient
	g, release, err := p.AcquireTransfer(ctx, a.Intent.Approval, plan)
	if err != nil {
		return nil, err
	}
	defer release()
	saved, err := readAttempt(d, a.ID)
	if err != nil {
		return nil, err
	}
	c := a.Intent
	if !matchesTransport(send, c.Loopback, r) || saved.revision != a.revision || saved.State != sending || !saved.Intent.same(c) || g.Retry != c.Retry || g.Job != c.Job || g.Scope != c.Scope || g.Step != c.Step || g.Recipient != r.Fingerprint() || c.Request != hashBytes([]byte(body)) || !g.Current() {
		return nil, ErrConflict
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	msg := delivery{recipient: r, body: body, stream: q.Stream, tools: q.Dialogue != nil && policy.DictionaryTools(q.Dialogue.Template), progress: q.Progress, late: func(raw string) error { return supplementReceipt(ctx, d, p, plan, c, []byte(raw)) }}
	if r.Stages() {
		// 登记后到接管前，旧结果可能失联或已恢复。按同一批准重核风险，不能沿用预览结论。
		_, previous, e := q.scan(ctx, d, c)
		if e != nil {
			return nil, e
		}
		if e = previous.check(g.Retry); e != nil {
			return nil, e
		}
		if q.CheckTurn != nil && !q.CheckTurn() {
			return nil, ErrConflict
		}
		// 登记后仍可换钥或改设置。与撤销共用锁，重读版本并只在最后一次核对通过时移交认证头。
		current, err := resolveService(d, c.Step != policy.Ask, r.Target, r.Mode == "live")
		if err != nil || current != r {
			return nil, ErrConflict
		}
		if err = d.WithKey(r.keySlot(), r.Profile.accountID(), r.KeyVersion, func(key string) { msg.credential = key }); err != nil {
			return nil, ErrConflict
		}
		if ctx.Err() != nil || !g.Current() {
			return nil, ErrConflict
		}
	}
	return send.accept(msg), nil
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

func receive(ctx context.Context, d *local.Data, p *policy.Policy, plan policy.ModelPlan, a attempt, r Reply) (Outcome, error) {
	// 替身可能先交付用量，等待期间不持锁。以最新读数合并，不能让先到回执冲掉主响应。
	u := usageOf([]byte(r.Usage))
	// policy 与尝试记录共用本数据根的提交锁。已锁住保存许可时直接提交，不能再取一次锁。
	var release func()
	var current func() bool
	if a.Intent.storesResponse() && r.Finish == "stop" {
		var err error
		current, release, err = p.AcquireResponse(ctx, a.Intent.Approval, plan)
		if err != nil {
			// 撤权后仍需核算已发生的传输，不保存正文。
			r.Content, r.Finish = "", "malformed"
		}
	}
	if release == nil {
		lock := d.CommitLock()
		lock.Lock()
		release = lock.Unlock
	}
	defer release()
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
	if stagedMode(a.Intent.Mode) {
		a.ResponseID, a.RequestID, a.Reason, a.RequestNumber = r.responseID, r.requestID, r.reason, r.requestNumber
	}
	switch r.Finish {
	case "stop":
		if len(r.Content) > 64<<10 || !utf8.ValidString(r.Content) {
			a.State = invalid
			break
		}
		if a.Intent.storesResponse() {
			if r.Content == "" {
				a.State = invalid
				break
			}
			a.Response = r.Content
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
	// 重读尝试或合并回执时也可能过期。保留可核实用量，禁止提交已失去暂存许可的正文。
	if a.State == received && current != nil && !current() {
		a.State, a.Answer, a.Response = invalid, "", ""
	}
	saved, err := commitAttempt(d, a, current)
	if errors.Is(err, local.ErrStageExpired) {
		// 未发布且仍在原提交锁内。保留同一尝试的标识与用量，禁止交付或自动重发。
		a.State, a.Answer, a.Response = invalid, "", ""
		saved, err = writeAttempt(d, a)
	}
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
