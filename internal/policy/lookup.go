package policy

import (
	"context"
	"crypto/rand"
	"time"
)

// 和已签收的问答分开。仅在当前进程记住接收范围，不保存原句，不推进权限修订。
type lookupWindow struct {
	session string
	head    Head
	until   time.Time
	used    bool
	edit    bool
}

// AllowLookup 为用户主动发起的本机查询签发一次接收号，不能保存输入或发给模型。
// 任意权限变更、重启或十五分钟到期都要重新请求，以免沿用过期读权。
func (p *Policy) AllowLookup(ctx context.Context, head Head, session string) (string, error) {
	return p.allowLocal(ctx, head, session, false)
}

// AllowEditInput 只准接收本次用户主动提交的待办命令，不能单独授予保存权。
func (p *Policy) AllowEditInput(ctx context.Context, head Head, session string) (string, error) {
	return p.allowLocal(ctx, head, session, true)
}

func (p *Policy) allowLocal(ctx context.Context, head Head, session string, edit bool) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	d, err := p.load()
	if err != nil {
		return "", err
	}
	s := p.status(d)
	if head != s.Head {
		return "", ErrConflict
	}
	if !edit && s.ChatStore(session) == "" || s.ReadGrant("chat", "offline", session) == "" {
		return "", ErrDenied
	}
	now := p.now()
	if p.lookups == nil {
		p.lookups = make(map[string]lookupWindow)
	}
	for id, w := range p.lookups {
		if !now.Before(w.until) || head != w.head {
			delete(p.lookups, id)
		}
	}
	if len(p.lookups) >= 512 {
		return "", ErrDenied
	}
	id := sum([]byte(rand.Text()))
	p.lookups[id] = lookupWindow{edit: edit, head: head, session: session, until: now.Add(15 * time.Minute)}
	return id, nil
}

// CheckLookup 在开始接收时消费一次许可。后续只能复核这次已接收的查询。
func (p *Policy) CheckLookup(session, id string, begin bool) error {
	return p.checkLocal(session, id, begin, false)
}

// CheckEditInput 在接收待办正文之前和完成之后各核对一次。
func (p *Policy) CheckEditInput(session, id string, begin bool) error {
	return p.checkLocal(session, id, begin, true)
}
func (p *Policy) checkLocal(session, id string, begin, edit bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	w, ok := p.lookups[id]
	if !ok || w.edit != edit || w.session != session || begin == w.used || !p.now().Before(w.until) {
		return ErrDenied
	}
	d, err := p.load()
	if err != nil {
		return err
	}
	if p.head(d) != w.head {
		return ErrDenied
	}
	if begin {
		w.used = true
		p.lookups[id] = w
	}
	return nil
}
