package app

import (
	"context"

	"github.com/Yhltmxh/Zhinian/internal/ime"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// IMECompare 仅比较明确选择的两份保存版本，不把任一版记作已经挂载。
type IMECompare struct {
	// From 为按行对照的起点。
	From IMERef `json:"from"`
	// To 为要查看的结果版本。
	To IMERef `json:"to"`
	// Revision 是发起比较时的词表修订。
	Revision uint64 `json:"revision"`
}

// IMEComparison 只列参与过两表输出的行，交付前仍须复核两版。
type IMEComparison struct {
	// IMECompare 固定比较方向和两份许可。
	IMECompare
	// Head 是核对读权时的策略修订。
	Head policy.Head `json:"head"`
	// Changes 按稳定编号分类。
	Changes ime.Difference `json:"changes"`
	// BeforeCount 为起点选用条数。
	BeforeCount int `json:"beforeCount"`
	// AfterCount 为结果选用条数。
	AfterCount int `json:"afterCount"`
}

// CompareIME 按权查看两版选用项的差异。交付前须再调用 ConfirmDelivery。
func (a *App) CompareIME(ctx context.Context, q IMECompare) (IMEComparison, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	proof := newIMEProof()
	defer proof.close()
	return a.compareIME(ctx, q, proof)
}

func (a *App) compareIME(ctx context.Context, q IMECompare, proof *imeProof) (IMEComparison, error) {
	if q.From.Version == 0 || q.To.Version == 0 || q.From.Version == q.To.Version {
		return IMEComparison{}, ErrInvalid
	}
	b, err := a.imeBook(ctx)
	if err != nil {
		return IMEComparison{}, err
	}
	b.proof = proof
	if b.revision() != q.Revision {
		return IMEComparison{}, ErrConflict
	}
	result, d, err := a.imeImpact(ctx, b, imeSources{Output: q.To, Baseline: q.From})
	if err != nil {
		return IMEComparison{}, err
	}
	return IMEComparison{IMECompare: q, Head: b.status.Head, Changes: *d, BeforeCount: len(d.Removed) + len(d.Changed) + len(d.Unchanged), AfterCount: result.Words + result.Phrases}, nil
}

// 比较保存版时只指定两端。导出时由后台从已经核实的回执取得上次发布和用户选定的部署基准。
type imeSources struct {
	// Output 是本次要生成两表的保存版。
	Output IMERef
	// Last 仅指同一目标的上次发布，未曾发布时为空。
	Last IMERef
	// Baseline 经明确选择，缺少时不计算差异。
	Baseline IMERef
}

// 上次导出只核验，不能自动充当起点。首次或未知仅返回整表，没有可展示的增删数字。
// 调用者持有 a.mu，交付前按同一组来源复核，不能用零值替换失去授权的版本。
func (a *App) imeImpact(ctx context.Context, b imeBook, s imeSources) (IMEOpened, *ime.Difference, error) {
	for _, ref := range []IMERef{s.Output, s.Last, s.Baseline} {
		if ref != (IMERef{}) && !b.readable(ref) {
			return IMEOpened{}, nil, ErrDenied
		}
	}
	out, err := a.openIME(ctx, b, s.Output)
	if err != nil {
		return IMEOpened{}, nil, err
	}
	if s.Last != (IMERef{}) && s.Last != s.Output && s.Last != s.Baseline {
		if _, err := a.openIME(ctx, b, s.Last); err != nil {
			return IMEOpened{}, nil, err
		}
	}
	if s.Baseline == (IMERef{}) {
		return out, nil, nil
	}
	origin := out
	if s.Baseline != s.Output {
		origin, err = a.openIME(ctx, b, s.Baseline)
		if err != nil {
			return IMEOpened{}, nil, err
		}
	}
	d := ime.Diff(origin.Rows, out.Rows)
	return out, &d, nil
}
