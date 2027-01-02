package policy

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

// Simulate 只记录用户核对过的词典请求。没有执行者可用它读取、写入或派发。
const Simulate Action = "simulate"

// 在首次预览时固定截止时间，审批和重交都不能延长。
const previewSeconds = int64(15 * 60)

// PreviewSeal 证明本进程曾提供这一批核对内容。它不是调用许可。
type PreviewSeal struct {
	// Expires 为后台确定的最晚有效时刻，Unix 秒，达到即失效。
	Expires int64 `json:"expires"`
	// Seal 绑定策略身份、修订、整批清单和期限。不能单独授权。
	Seal string `json:"seal"`
}

// 片段摘要依序存于 LocalCommand.Records，其余依据在同一次决定中固定。
type simulationScope struct {
	// Stage 只表示本次另有恢复许可。无此字段的旧离线记录不能用于新协议。
	Stage bool `json:"stage,omitzero"`
	// Template 绑定用途、步骤、模板版本和静态字节。
	Template string `json:"template"`
	// Recipient 覆盖接收方、设置修订、全部选项和指定来源。
	Recipient string `json:"recipient"`
	// Expires 取用户看到的原始截止时间。
	Expires int64 `json:"expires"`
	// Ticket 只为重交核对原参数，不留可回传的签名。
	Ticket string `json:"ticket"`
}

type simulationDecision struct {
	scope  string
	plan   ModelPlan
	ticket PreviewSeal
}

func (s simulationScope) validAt(now time.Time) bool {
	return s.Expires > now.Unix() && s.Expires <= now.Unix()+previewSeconds
}

func (c LocalCommand) validSimulation() bool {
	s := c.Simulation
	words := c.Source == "ime-model" && c.Collection == "dictionary"
	dialogue := c.Source == "chat-model" && (c.Collection == Ask || c.Collection == Understand) && c.Action.dispatch() && len(c.Records) == 1
	if c.Action != Simulate && !c.Action.dispatch() || s == nil || s.Stage && !c.Action.dispatch() || c.Action == Outbound && !s.Stage || (!words && !dialogue) ||
		c.Grant != "" || c.Backup != nil || c.Export != nil || c.Assignment != nil || c.Rule != nil ||
		len(c.Records) == 0 || len(c.Records) > 65 || s.Expires <= 0 || !versionPattern.MatchString(s.Template) ||
		!versionPattern.MatchString(s.Recipient) || !versionPattern.MatchString(s.Ticket) {
		return false
	}
	seen := make(map[string]bool)
	for _, r := range c.Records {
		if seen[r] || !versionPattern.MatchString(r) {
			return false
		}
		seen[r] = true
	}
	return true
}

// 每次核对只用策略自己的身份和从原件重建的范围，不能接受页面重算的摘要。
func (p *Policy) sealPreview(h Head, scope string, expires int64) string {
	mac := hmac.New(sha256.New, []byte(p.simulationKey))
	raw := strings.Join([]string{"dictionary-preview-v1", h.Identity, strconv.FormatUint(h.Revision, 10), scope, strconv.FormatInt(expires, 10)}, "\x00")
	mac.Write([]byte(raw))
	return hex.EncodeToString(mac.Sum(nil))
}

// 本机截止时间以秒计。这里只保护本进程已观察到的到期事实，不将预览写到磁盘。
func (p *Policy) observeSimulation(now time.Time) bool {
	now = now.UTC()
	if now.Before(p.simulationTime) {
		return false
	}
	p.simulationTime = now
	return true
}

// 只允许在策略锁内调用。时间、授权、原件和模板须同时有效。
func (p *Policy) checkPreview(status Status, plan ModelPlan, ticket PreviewSeal, now time.Time) error {
	// 即便重建清单时已回拨，也要记住后续观察到的截止时刻，避免下一次重交恢复旧预览。
	observed := p.observeSimulation(now)
	if !observed || !status.simulationTime || ticket.Expires <= now.Unix() || ticket.Expires > now.Unix()+previewSeconds ||
		!hmac.Equal([]byte(ticket.Seal), []byte(p.sealPreview(status.Head, plan.Digest(), ticket.Expires))) {
		return ErrConflict
	}
	if !plan.Valid(status) {
		return ErrDenied
	}
	return nil
}

// PreviewWords 在短锁内核对计划，首次签发预览，交付前以原签名复核。
// 非空编号仅说明本批有未过期的同范围演示记录，不能用于派发。
func (p *Policy) PreviewWords(ctx context.Context, h Head, plan ModelPlan, previous *PreviewSeal) (PreviewSeal, string, error) {
	if plan.dialogue != nil {
		return PreviewSeal{}, "", ErrDenied
	}
	return p.previewPlan(ctx, h, plan, previous)
}

func (p *Policy) previewPlan(ctx context.Context, h Head, plan ModelPlan, previous *PreviewSeal) (PreviewSeal, string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return PreviewSeal{}, "", err
	}
	d, err := p.load()
	if err != nil {
		return PreviewSeal{}, "", err
	}
	status := p.status(d)
	if h != status.Head {
		return PreviewSeal{}, "", ErrConflict
	}
	now := p.now()
	var ticket PreviewSeal
	if previous == nil {
		ticket.Expires = now.Unix() + previewSeconds
		ticket.Seal = p.sealPreview(h, plan.Digest(), ticket.Expires)
	} else {
		ticket = *previous
	}
	if err := p.checkPreview(status, plan, ticket, now); err != nil {
		return PreviewSeal{}, "", err
	}
	if err := ctx.Err(); err != nil {
		return PreviewSeal{}, "", err
	}
	g := status.simulated[plan.Digest()]
	// 重建清单和复核原件之间可能跨过旧批准的截止秒。
	if g.Expires <= now.Unix() {
		return ticket, "", nil
	}
	return ticket, g.ID, nil
}

// WordReceipt 只按原命令和当前原件查账。缺少模板和接收方的依据不能创建新决定。
func (p *Policy) WordReceipt(ctx context.Context, c LocalCommand, n NoteProof, scope string, ticket PreviewSeal) (Receipt, error) {
	r, _, err := p.ApproveWords(ctx, c, ModelPlan{note: n}, scope, ticket)
	return r, err
}

// ApproveWords 只按原预览和重新取得的依据保存模拟决定。先核对同键回执，
// 新决定必须复核原签名、许可、原件和期限。重启只能查回已落盘的原决定。
func (p *Policy) ApproveWords(ctx context.Context, c LocalCommand, plan ModelPlan, scope string, ticket PreviewSeal) (Receipt, bool, error) {
	if plan.mode != "" || c.Action != Simulate || plan.dialogue != nil {
		return Receipt{}, false, ErrDenied
	}
	return p.approvePlan(ctx, c, plan, scope, ticket)
}

func (p *Policy) approvePlan(ctx context.Context, c LocalCommand, plan ModelPlan, scope string, ticket PreviewSeal) (Receipt, bool, error) {
	if c.Simulation != nil || c.Source != "" || c.Collection != "" || len(c.Records) != 0 || !versionPattern.MatchString(ticket.Seal) {
		return Receipt{}, false, ErrDenied
	}
	c.Source, c.Collection = "ime-model", "dictionary"
	if plan.dialogue != nil {
		c.Source, c.Collection = "chat-model", plan.step
	}
	c.Records = plan.records()
	c.Simulation = &simulationScope{Stage: plan.stages(), Template: plan.template, Recipient: plan.recipient, Expires: ticket.Expires, Ticket: sum([]byte(ticket.Seal))}
	return p.decide(ctx, c, &simulationDecision{scope: scope, plan: plan, ticket: ticket})
}

// 同一请求只核对当时的范围与提交参数，不用新配置或新模板替换旧回执。
// c.Records 仍来自刚固定的笔记，换字段、用途或版本都不会得到相同命令摘要。
func (s simulationDecision) sameReceipt(c LocalCommand, e entry) bool {
	old := e.Command.Simulation
	if old == nil || s.scope != wordScope(old.Template, old.Recipient, e.Command.Records) {
		return false
	}
	copyScope := *c.Simulation
	copyScope.Recipient, copyScope.Template = old.Recipient, old.Template
	c.Simulation = &copyScope
	return c.hash() == e.Hash
}

// RecordedSimulation 只向相同范围提供最近未撤销的决定号。过期和重启后仅供查账。
func (s Status) RecordedSimulation(scope string) string { return s.simulated[scope].ID }
