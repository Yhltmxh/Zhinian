package app

import (
	"context"

	"github.com/Yhltmxh/Zhinian/internal/ime"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// IMESourceCheck 只核对已展示的版本和本页未保存的候选，不接收词条或路径。
type IMESourceCheck struct {
	// Versions 对应当前页面在看的版本，含导出与回退基准。
	Versions []IMERef `json:"versions"`
	// Tickets 仅含临时草稿中新建议的来源凭据。
	Tickets []string `json:"tickets"`
}

// CheckIMESources 在页面显示期间再次核对来源，只返回当次权限修订。
func (a *App) CheckIMESources(ctx context.Context, q IMESourceCheck) (policy.Head, error) {
	if len(q.Versions)+len(q.Tickets) == 0 || len(q.Versions) > 3 || len(q.Tickets) > ime.MaxRows {
		return policy.Head{}, ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	b, err := a.imeBook(ctx)
	if err != nil {
		return policy.Head{}, err
	}
	defer b.proof.close()
	// 同一对照版只核一次。草稿关闭选材面板后依然需要核对当时的编辑起点。
	opened := make(map[IMERef]bool)
	check := func(ref IMERef) error {
		if opened[ref] {
			return nil
		}
		if _, err := a.openIME(ctx, b, ref); err != nil {
			return err
		}
		opened[ref] = true
		return nil
	}
	for _, ref := range q.Versions {
		if err := check(ref); err != nil {
			return policy.Head{}, err
		}
	}
	if len(q.Tickets) > 0 {
		events, err := a.reviewLog()
		if err != nil {
			return policy.Head{}, err
		}
		for _, token := range q.Tickets {
			s, err := a.readTicket(token)
			if err != nil {
				return policy.Head{}, err
			}
			if s.Against != b.ref(b.revision()) {
				return policy.Head{}, ErrConflict
			}
			if s.Against.Version != 0 {
				if err = check(s.Against); err != nil {
					return policy.Head{}, err
				}
			}
			words, err := a.verifySuggestion(ctx, b, s)
			if err != nil {
				return policy.Head{}, err
			}
			if _, err = b.pendingItem(s, words, events); err != nil {
				return policy.Head{}, err
			}
		}
	}
	if err := a.confirmProof(ctx, b); err != nil {
		return policy.Head{}, err
	}
	return b.status.Head, ctx.Err()
}

// 另一项的决定可以与本页草稿并存。修改本项，或撤掉再重授结果保存许可，均使旧票失效。
func (b imeBook) pendingItem(q imeSuggestion, checked verifiedWords, events []imeDecisionRecord) (uint64, error) {
	if q.Item < 1 || q.Item > len(checked.batch.Items) || q.Store == "" || q.Store != checked.store {
		return 0, ErrDenied
	}
	v := IMECandidates{ID: q.ID, Items: make([]IMECandidate, len(checked.batch.Items))}
	if err := b.reviewState(&v, events); err != nil {
		return 0, err
	}
	item := v.Items[q.Item-1]
	if item.State != "pending" || q.Revision < item.last || q.Revision > v.Revision {
		return 0, ErrConflict
	}
	return v.Revision, nil
}
