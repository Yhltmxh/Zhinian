package app

import (
	"context"
	"errors"

	"github.com/Yhltmxh/Zhinian/internal/distill"
	"github.com/Yhltmxh/Zhinian/internal/library"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 一次展示、提交或发布共享一组原件。同一笔记只固定一次，同一输入只核对一次结果。
// 只存在于当前调用链，持有者无论成功失败都须在交接点释放，绝不保留到下一次预览。
type imeProof struct {
	notes   map[IMENote]*library.WordSource
	checked map[string]verifiedWords
	wants   []policy.Access
	// stale 区分核对中另页推进了状态与原件本身失效。只可重查进度，不能重做提交。
	stale bool
}

func newIMEProof() *imeProof {
	return &imeProof{notes: make(map[IMENote]*library.WordSource), checked: make(map[string]verifiedWords)}
}

type verifiedWords struct {
	input       IMEInput
	fields      []library.WordField
	batch       distill.WordBatch
	read, store string
}

func (p *imeProof) close() {
	if p == nil {
		return
	}
	for _, s := range p.notes {
		s.Close()
	}
	p.checked = nil
	p.notes = nil
	p.wants = nil
}

func (p *imeProof) valid() bool {
	if p == nil || p.notes == nil || p.stale {
		return false
	}
	for _, s := range p.notes {
		if !s.Valid() {
			return false
		}
	}
	return true
}

// 已持有任务锁。在授权锁外读取单篇，回锁后重新核对停服、编辑器、任务和策略修订。
// 写新版本必先推进策略修订。异步导出还可独立取消或换代，须单独核实进度。
func (a *App) holdNote(ctx context.Context, b imeBook, n IMENote) (*library.WordSource, error) {
	if s := b.proof.notes[n]; s != nil {
		return s, nil
	}
	stamp, draft, active := a.imeProgress, a.imeDraft, a.imeActive.id
	a.mu.Unlock()
	s, err := a.pinIMENote(ctx, n)
	a.mu.Lock()
	if err == nil {
		b.proof.notes[n] = s
	}
	b.proof.stale = stamp != a.imeProgress || draft != a.imeDraft || active != a.imeActive.id
	if a.stopped {
		return nil, ErrStopped
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	h, check := a.policy.Head()
	if check != nil {
		return nil, permissionError(check)
	}
	b.proof.stale = b.proof.stale || h != b.status.Head
	if b.proof.stale {
		return nil, ErrConflict
	}
	if a.backup != "" {
		return nil, ErrBackingUp
	}
	return s, err
}

// 必须先有版本读权或本次使用的草稿凭据。提取时按实际输入逐项验权，不能只核命中的一个字段。
func (a *App) verifySuggestion(ctx context.Context, b imeBook, q imeSuggestion) (verifiedWords, error) {
	if prior, ok := b.proof.checked[q.ID]; ok {
		if prior.read != q.Read || !prior.input.same(q.IMEInput) {
			return verifiedWords{}, ErrDenied
		}
		return prior, nil
	}
	s, err := a.holdNote(ctx, b, q.Selection.IMENote)
	if err != nil {
		return verifiedWords{}, err
	}
	fields, batch, err := a.extractWords(ctx, s, b.status, q.IMEInput)
	if err != nil {
		return verifiedWords{}, err
	}
	if q.ID != batch.Key || q.Read == "" || b.status.ReadGrant("ime-result", q.Mode, batch.Record()) != q.Read {
		return verifiedWords{}, ErrDenied
	}
	if err = batch.Verify(ctx, a.data, a.policy, q.Read); err != nil {
		return verifiedWords{}, permissionError(err)
	}
	store, _ := b.status.ResultStore(q.Mode, batch.Record())
	v := verifiedWords{input: q.IMEInput, fields: fields, batch: batch, read: q.Read, store: store}
	b.proof.checked[q.ID] = v
	b.proof.wants = append(b.proof.wants, wordReads(s, fields)...)
	b.proof.wants = append(b.proof.wants, policy.Access{Action: policy.Read, Source: "ime-result", Collection: q.Mode, Record: batch.Record(), Grant: q.Read})
	return v, nil
}

// 在短锁里按原修订复核所有来源，任一失效整版停止。保存与发布还在各自提交锁里检查句柄。
func (a *App) confirmProof(ctx context.Context, b imeBook) error {
	if len(b.proof.wants) == 0 {
		return ctx.Err()
	}
	release, err := a.policy.AcquireReads(ctx, b.status.Head, b.proof.wants)
	if err != nil {
		return permissionError(err)
	}
	defer release()
	if !b.proof.valid() {
		return ErrConflict
	}
	return ctx.Err()
}

// 来源失权不表示已发布的两表损坏。清单只提示受限，保留原目录和成功回执。
func imeSourceRestricted(err error) bool {
	return errors.Is(err, ErrDenied) || errors.Is(err, ErrDirectory) || errors.Is(err, ErrConflict)
}
