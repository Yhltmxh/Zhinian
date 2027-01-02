package app

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"os"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// IMEResultPermit 按相同的来源和步骤分别批准建议存储或读取。不能提交回答正文。
type IMEResultPermit struct {
	// Decision 只批准本次指定用途。
	Decision
	// IMEInput 定位原件和全部输入。
	IMEInput
	// ID 为后台预览给出的步骤编号。
	ID string `json:"id"`
}

// IMEReview 为一个候选的明确决定。采用随词表版本原子提交，不能由本命令直接写入。
type IMEReview struct {
	// IMEInput 按本次有效许可重核已保存的结果。
	IMEInput
	// ID 绑定稳定步骤。
	ID string `json:"id"`
	// Store 绑定开始审阅时生效的结果保存许可，撤销后重授不能沿用旧命令。
	Store string `json:"store"`
	// Read 为当前结果读权。
	Read string `json:"read"`
	// Revision 是本批审阅修订。
	Revision uint64 `json:"revision"`
	// Item 按原建议顺序从 1 起计数。
	Item int `json:"item"`
	// Choice 只允许 hold、reject 或 resume。
	Choice string `json:"choice"`
	// RequestKey 用于重交核账，不随重试改变。
	RequestKey string `json:"requestKey"`
}

// IMEReviewed 只回执本次决定，不交付原建议。
type IMEReviewed struct {
	// RequestKey 对应原命令。
	RequestKey string `json:"requestKey"`
	// Revision 为决定落盘后的本批修订。
	Revision uint64 `json:"revision"`
}

// 审阅清单不存正文和改码。采用事实只取自已提交版本，不在这里补写第二份。
type imeDecisionRecord struct {
	// Result 对话重交只取回执时验证原结果读权。旧词表页决定沿用原格式。
	Result string `json:"result,omitzero"`
	// Mode 绑定原结果用途。
	Mode string `json:"mode,omitzero"`
	// IMEReviewed 重交时查回原回执。
	IMEReviewed
	// Hash 绑定原命令的所有参数。
	Hash string `json:"hash"`
	// Batch 为稳定的步骤号。
	Batch string `json:"batch"`
	// Item 按原建议列表定位。
	Item int `json:"item"`
	// Choice 不包含采用。
	Choice string `json:"choice"`
}

func reviewState(choice string) string {
	switch choice {
	case "hold":
		return "held"
	case "reject":
		return "rejected"
	case "resume":
		return "pending"
	}
	return ""
}

// 独立的身份标记只保存审阅前缀的摘要。清单切换后、标记落稳前中断允许领先一代。
func reviewMark(events []imeDecisionRecord) []byte {
	body, err := json.Marshal(events)
	if err != nil {
		return nil
	}
	return []byte(`"` + checksum(body) + `"`)
}

// 丢失整份审阅或回退后不得恢复拒绝项。标记和清单都没有才按初次审阅处理。
func (a *App) reviewLog() ([]imeDecisionRecord, error) {
	snap, err := a.data.ReadSnapshot("ime-reviews", "choices")
	mark, markErr := a.data.ReadSnapshot("identity", "ime-reviews")
	missing := errors.Is(markErr, os.ErrNotExist)
	if errors.Is(err, os.ErrNotExist) && missing {
		return nil, nil
	}
	var events []imeDecisionRecord
	if err != nil || json.Unmarshal(snap.Body, &events, json.RejectUnknownMembers(true)) != nil || uint64(len(events)) != snap.Revision {
		return nil, ErrStorage
	}
	if missing {
		if snap.Revision != 1 {
			return nil, ErrStorage
		}
	} else if markErr != nil || mark.Revision > snap.Revision || snap.Revision-mark.Revision > 1 || !bytes.Equal(mark.Body, reviewMark(events[:mark.Revision])) {
		return nil, ErrStorage
	}
	seen := make(map[string]bool)
	for _, e := range events {
		if (e.Result != "" || e.Mode != "") && (!digestID.MatchString(e.Result) || e.Mode != "sample" && e.Mode != "local" && e.Mode != "offline" && e.Mode != "live") {
			return nil, ErrStorage
		}
		if !commandKey.MatchString(e.RequestKey) || seen[e.RequestKey] || !digestID.MatchString(e.Batch) || !digestID.MatchString(e.Hash) || e.Item < 1 || e.Item > 32 || e.Revision == 0 || reviewState(e.Choice) == "" {
			return nil, ErrStorage
		}
		seen[e.RequestKey] = true
	}
	return events, nil
}

// 仅对当前已获读权的批次还原审阅。逐版合并采用事实，不依赖落版后的第二次写入。
// 暂缓和拒绝与采用共用修订序列，有间断、重复或已采用后再改决定均停止。
func (b imeBook) reviewState(v *IMECandidates, events []imeDecisionRecord) error {
	for i := range v.Items {
		v.Items[i].State = "pending"
	}
	type transition struct {
		item    int
		state   string
		version uint64
	}
	steps := make(map[uint64]transition)
	for _, e := range events {
		if e.Batch != v.ID {
			continue
		}
		if _, seen := steps[e.Revision]; seen {
			return ErrStorage
		}
		steps[e.Revision] = transition{item: e.Item, state: reviewState(e.Choice)}
	}
	for i, entry := range b.index.Entries {
		for _, use := range entry.Adopted {
			if use.Batch != v.ID {
				continue
			}
			if _, seen := steps[use.Revision]; seen {
				return ErrStorage
			}
			steps[use.Revision] = transition{item: use.Item, state: "adopted", version: uint64(i + 1)}
		}
	}
	for n := uint64(1); n <= uint64(len(steps)); n++ {
		d := steps[n]
		if d.item < 1 || d.item > len(v.Items) {
			return ErrStorage
		}
		it := &v.Items[d.item-1]
		if it.State == "adopted" || d.state == "adopted" && it.State != "pending" {
			return ErrStorage
		}
		v.Revision = n
		it.State, it.Version, it.last = d.state, d.version, n
	}
	return nil
}

// ReviewIME 在同一次复核中提交暂缓、拒绝或明确恢复。旧修订和同键改参不生效。
// 未知提交结果可按原键查回。执行时须仍有结果存储、阅读和全部原件用途。
func (a *App) ReviewIME(ctx context.Context, c IMEReview) (IMEReviewed, error) {
	return a.reviewIME(ctx, c, nil)
}

// 对话交来的决定仍走原审阅日志，落盘前额外复核会话和查询时的对照版本。
func (a *App) reviewIME(ctx context.Context, c IMEReview, scope *reviewScope) (IMEReviewed, error) {
	if !commandKey.MatchString(c.RequestKey) || !digestID.MatchString(c.ID) || !grantName.MatchString(c.Read) || c.Item < 1 || c.Item > 32 || reviewState(c.Choice) == "" {
		return IMEReviewed{}, ErrInvalid
	}
	c.IMEInput = c.IMEInput.clone()
	picked, err := a.pickBatch(ctx, c.IMEInput)
	if err != nil {
		return IMEReviewed{}, err
	}
	defer picked.source.Close()
	if c.ID != picked.batch.Key {
		return IMEReviewed{}, ErrConflict
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	b, err := a.imeBook(ctx)
	if err != nil {
		return IMEReviewed{}, err
	}
	if a.backup != "" {
		return IMEReviewed{}, ErrBackingUp
	}
	if scope != nil {
		if err = a.checkReviewScope(b, *scope); err != nil {
			return IMEReviewed{}, err
		}
	}
	if b.status.Head != picked.status.Head {
		return IMEReviewed{}, ErrConflict
	}
	v := IMECandidates{IMEInput: c.IMEInput, ID: c.ID}
	if err = a.resultFor(ctx, &v, picked.batch, b.status); err != nil {
		return IMEReviewed{}, err
	}
	if v.Read != c.Read {
		return IMEReviewed{}, ErrDenied
	}
	// 序号是否存在也属于结果内容，只有本批读权有效时才能区分。
	if c.Item > len(picked.batch.Items) {
		return IMEReviewed{}, ErrConflict
	}
	v.Items = make([]IMECandidate, len(picked.batch.Items))
	events, err := a.reviewLog()
	if err != nil {
		return IMEReviewed{}, err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return IMEReviewed{}, ErrInvalid
	}
	hash := checksum(raw)
	entry := imeDecisionRecord{Batch: c.ID, Item: c.Item, Choice: c.Choice}
	if scope != nil {
		hash = scope.hash
		entry.Mode, entry.Result = c.Mode, picked.batch.Record()
	}
	for _, e := range events {
		if e.RequestKey != c.RequestKey {
			continue
		}
		if e.Hash != hash {
			return IMEReviewed{}, ErrConflict
		}
		return e.IMEReviewed, nil
	}
	// 核账只需当前读权。新决定须另验原命令中的保存许可。
	if c.Store == "" || c.Store != v.Store {
		return IMEReviewed{}, ErrDenied
	}
	if err = b.reviewState(&v, events); err != nil {
		return IMEReviewed{}, err
	}
	state := v.Items[c.Item-1].State
	if v.Revision != c.Revision || state == "adopted" || reviewState(c.Choice) == state || state == "rejected" && c.Choice != "resume" {
		return IMEReviewed{}, ErrConflict
	}
	ack := IMEReviewed{RequestKey: c.RequestKey, Revision: c.Revision + 1}
	entry.IMEReviewed, entry.Hash = ack, hash
	events = append(events, entry)
	body, err := json.Marshal(events)
	if err != nil || len(body) > local.SnapshotLimit {
		return IMEReviewed{}, ErrCapacity
	}
	// 在同一短锁内确认策略仍是核实保存权时的修订，并复核原件、用途和结果读权再提交。
	wants := wordReads(picked.source, picked.fields)
	wants = append(wants, policy.Access{Source: "ime-result", Collection: c.Mode, Action: policy.Read, Record: picked.batch.Record(), Grant: c.Read})
	release, err := a.policy.AcquireReads(ctx, b.status.Head, wants)
	if err != nil {
		return IMEReviewed{}, permissionError(err)
	}
	defer release()
	if !picked.source.Valid() {
		return IMEReviewed{}, ErrConflict
	}
	// 首先补齐前一次可能中断的标记。发布清单后即使补标记失败也只能按原命令查回。
	if len(events) > 1 {
		if err = a.markReviews(events[:len(events)-1]); err != nil {
			return IMEReviewed{}, err
		}
	}
	a.imeProgress++
	if _, err = a.data.SaveSnapshot("ime-reviews", "choices", uint64(len(events)-1), body); err != nil {
		return IMEReviewed{}, ErrStorage
	}
	if err = a.markReviews(events); err != nil {
		return IMEReviewed{}, err
	}
	return ack, nil
}

func (a *App) markReviews(events []imeDecisionRecord) error {
	const name = "ime-reviews"
	n := uint64(len(events))
	body := reviewMark(events)
	mark, err := a.data.ReadSnapshot("identity", name)
	if err == nil && mark.Revision == n && bytes.Equal(mark.Body, body) {
		return nil
	}
	if !(errors.Is(err, os.ErrNotExist) && n == 1 || err == nil && mark.Revision+1 == n) {
		return ErrStorage
	}
	if _, err := a.data.SaveSnapshot("identity", name, n-1, body); err != nil {
		return ErrStorage
	}
	return nil
}
