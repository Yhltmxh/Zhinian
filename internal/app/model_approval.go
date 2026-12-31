package app

import (
	"context"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ModelApproval 只回传预览引用和当时的策略状态。正文、模板和配置由各自的所有者重建。
type ModelApproval struct {
	// Decision 同一次点击重交时不可更新修订或更换身份。
	Decision
	// Selection 仅含单篇笔记和各项用途的引用。
	Selection IMEMaterials `json:"selection"`
	// Scope 是用户核对过的完整范围摘要。
	Scope string `json:"scope"`
	// Ticket 必须与原预览一致，不允许延长有效期。
	Ticket policy.PreviewSeal `json:"ticket"`
	// Simulation 必须明确为真，演示批准不会派发。
	Simulation bool `json:"simulation"`
}

// ApproveModel 只记录本机模拟决定。固定原件失败可能登记失联，不修改主库。
// 回执不明时沿用原键原参核对，权限、版本或设置变化时须重查。撤销使用 Revoke。
func (a *App) ApproveModel(ctx context.Context, c ModelApproval) (policy.Receipt, error) {
	if !c.Simulation || !commandKey.MatchString(c.RequestKey) || !digestID.MatchString(c.ExpectedIdentity) ||
		!digestID.MatchString(c.Scope) || !digestID.MatchString(c.Ticket.Seal) || c.Ticket.Expires <= 0 {
		return policy.Receipt{}, ErrInvalid
	}
	var receipt policy.Receipt
	err := a.withModelPlan(ctx, c.Selection, func(v ModelPreview, plan policy.WordPlan) error {
		if c.Scope != v.Scope {
			return ErrConflict
		}
		// 策略先查原键，在同一把锁内对新决定验原修订与原预览，不在此处补填最新值。
		r, _, err := a.policy.ApproveWords(ctx, c.command(policy.Simulate), plan, c.Ticket)
		if err != nil {
			return permissionError(err)
		}
		receipt = r
		return nil
	})
	return receipt, err
}
