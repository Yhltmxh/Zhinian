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
	plan   WordPlan
	ticket PreviewSeal
}

func (s simulationScope) validAt(now time.Time) bool {
	return s.Expires > now.Unix() && s.Expires <= now.Unix()+previewSeconds
}

func (c LocalCommand) validSimulation() bool {
	s := c.Simulation
	if c.Action != Simulate || s == nil || c.Source != "ime-model" || c.Collection != "dictionary" ||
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
func (p *Policy) sealPreview(h Head, plan WordPlan, expires int64) string {
	mac := hmac.New(sha256.New, []byte(p.simulationKey))
	raw := strings.Join([]string{"dictionary-preview-v1", h.Identity, strconv.FormatUint(h.Revision, 10), plan.Digest(), strconv.FormatInt(expires, 10)}, "\x00")
	mac.Write([]byte(raw))
	return hex.EncodeToString(mac.Sum(nil))
}

// 本机截止时间以秒计。这里只保护本进程已观察到的到期事实，不将预览写到磁盘。
func (p *Policy) observeSimulation(now time.Time) bool {
	if now.Unix() < p.simulationSecond {
		return false
	}
	p.simulationSecond = now.Unix()
	return true
}

// 只允许在策略锁内调用。时间、授权、原件和模板须同时有效。
func (p *Policy) checkPreview(status Status, plan WordPlan, ticket PreviewSeal, now time.Time) error {
	if !p.observeSimulation(now) || ticket.Expires <= now.Unix() || ticket.Expires > now.Unix()+previewSeconds ||
		!hmac.Equal([]byte(ticket.Seal), []byte(p.sealPreview(status.Head, plan, ticket.Expires))) {
		return ErrConflict
	}
	if !plan.Valid(status) {
		return ErrDenied
	}
	return nil
}

// PreviewWords 在短锁内核对计划，首次签发预览，交付前以原签名复核。
// 非空编号仅说明本批有未过期的同范围演示记录，不能用于派发。
func (p *Policy) PreviewWords(ctx context.Context, h Head, plan WordPlan, previous *PreviewSeal) (PreviewSeal, string, error) {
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
		ticket.Seal = p.sealPreview(h, plan, ticket.Expires)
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

// ApproveWords 只按原预览和重新取得的依据保存模拟决定。先核对同键回执，
// 新决定必须复核原签名、许可、原件和期限。重启只能查回已落盘的原决定。
func (p *Policy) ApproveWords(ctx context.Context, c LocalCommand, plan WordPlan, ticket PreviewSeal) (Receipt, bool, error) {
	if c.Action != Simulate || c.Simulation != nil || c.Source != "" || c.Collection != "" || len(c.Records) != 0 || !versionPattern.MatchString(ticket.Seal) {
		return Receipt{}, false, ErrDenied
	}
	c.Source, c.Collection = "ime-model", "dictionary"
	c.Records = plan.records()
	c.Simulation = &simulationScope{Template: plan.template, Recipient: plan.recipient, Expires: ticket.Expires, Ticket: sum([]byte(ticket.Seal))}
	return p.decide(ctx, c, &simulationDecision{plan: plan, ticket: ticket})
}
