package app

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"

	"github.com/Yhltmxh/Zhinian/internal/ime"
	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 只在允许保存整批建议时登记选材引用，内容限字段号、授权号、任务号和片段边界。
// 以决定中的输入摘要定位。中断留下的单独引用不能代替结果，也不含标题、标签或建议文本。
func (a *App) keepSelection(ctx context.Context, cmd policy.LocalCommand, grant string, raw []byte, picked imeBatch) error {
	if cmd.Source != "ime-result" || cmd.WordInput != checksum(raw) {
		return ErrInvalid
	}
	release, err := a.policy.AcquireStore(ctx, grant, cmd)
	if err != nil {
		return permissionError(err)
	}
	defer release()
	if !picked.source.Valid() {
		return ErrConflict
	}
	s, err := a.data.ReadSnapshot("ime-links", cmd.WordInput)
	if err == nil {
		if s.Revision != 1 || checksum(s.Body) != cmd.WordInput {
			return ErrStorage
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return ErrStorage
	}
	if _, err = a.data.SaveSnapshot("ime-links", cmd.WordInput, 0, raw); err != nil {
		return ErrStorage
	}
	return nil
}

// 已采用的旧版原行仍可能带有完整来源。无引用且不能从获准版本复核时，只提示可见范围。
func (a *App) originalInput(ctx context.Context, b imeBook, r policy.ResultRef, read string) (IMEInput, error) {
	release, err := a.policy.Acquire(ctx, policy.Access{Grant: read, Action: policy.Read, Source: "ime-result", Collection: r.Mode, Record: r.Record})
	if err != nil {
		return IMEInput{}, permissionError(err)
	}
	s, err := a.data.ReadSnapshot("ime-links", r.Input)
	release()
	if errors.Is(err, os.ErrNotExist) {
		for _, old := range b.proof.checked {
			if old.batch.Record() == r.Record && old.input.Mode == r.Mode && old.read == read {
				return old.input.clone(), nil
			}
		}
		return IMEInput{}, ErrNotFound
	}
	var q IMEInput
	if err != nil || s.Revision != 1 || checksum(s.Body) != r.Input || json.Unmarshal(s.Body, &q, json.RejectUnknownMembers(true)) != nil || q.Mode != r.Mode {
		return IMEInput{}, ErrStorage
	}
	return q, nil
}

// 不把当前重算当成历史事实。核实整份结果后，才合并审阅、采用和冲突。
func (a *App) dictionaryBatch(ctx context.Context, b imeBook, r policy.ResultRef, events []imeDecisionRecord, rows []ime.Row) (IMECandidates, error) {
	read := b.status.ReadGrant("ime-result", r.Mode, r.Record)
	if read == "" {
		return IMECandidates{}, ErrDenied
	}
	q, err := a.originalInput(ctx, b, r, read)
	if err != nil {
		return IMECandidates{}, err
	}
	// 保存时的引用固定原任务。用户明确重选并复用后，两页都按该任务的新选材核权，
	// 仍须重查原件、证据和结果编号。已采用的版本继续受保存时的来源限制。
	if q.modelResult() && a.protocol() {
		task, e := a.readModel(q.Task)
		if e != nil || task.Recipient.Mode != a.mode() || task.wordAttempt().Mode() != q.Mode || task.Job.State != "waiting_review" || task.Job.Cancelled || task.WordRecord != r.Record {
			return IMECandidates{}, ErrDenied
		}
		q.Selection = task.Selection
	}
	s, err := a.holdNote(ctx, b, q.Selection.IMENote)
	if err != nil {
		return IMECandidates{}, err
	}
	fields, batch, err := a.extractWords(ctx, s, b.status, q)
	if err != nil {
		return IMECandidates{}, err
	}
	if batch.Record() != r.Record {
		return IMECandidates{}, ErrDenied
	}
	if err = batch.Verify(ctx, a.data, a.policy, read); err != nil {
		// 原件、授权和共享索引已单独核对。仅这一份建议文件丢失不影响其他批次。
		if errors.Is(err, local.ErrDamaged) {
			return IMECandidates{}, ErrNotFound
		}
		return IMECandidates{}, permissionError(err)
	}
	b.proof.wants = append(b.proof.wants, wordReads(s, fields)...)
	b.proof.wants = append(b.proof.wants, policy.Access{Grant: read, Action: policy.Read, Source: "ime-result", Collection: r.Mode, Record: r.Record})
	store, _ := b.status.ResultStore(r.Mode, r.Record)
	v := IMECandidates{Head: b.status.Head, IMEInput: q, ID: batch.Key, Store: store, Read: read, Saved: true}
	v.Items, err = reviewWords(batch, fields, rows, nil)
	if err != nil {
		return IMECandidates{}, err
	}
	if err = b.reviewState(&v, events); err != nil {
		return IMECandidates{}, err
	}
	return v, nil
}

// 以保存决定的先后定位当时已发布的版本。未授权阅读时不报告该版冲突。
func (b imeBook) beforeResult(r policy.ResultRef) IMERef {
	for i := len(b.index.Entries) - 1; i >= 0; i-- {
		if b.index.Entries[i].Command.ExpectedRevision+1 < r.Revision {
			return b.ref(uint64(i + 1))
		}
	}
	return IMERef{}
}

func (a *App) candidateFacts(ctx context.Context, b imeBook, v *DictionaryView) error {
	events, err := a.reviewLog()
	if err != nil {
		return err
	}
	seen := map[uint64][]ime.Row{}
	for _, r := range b.status.ResultRefs() {
		if b.status.ReadGrant("ime-result", r.Mode, r.Record) == "" {
			v.Partial = true
			continue
		}
		prior := b.beforeResult(r)
		var rows []ime.Row
		if v.Action != "summary" && prior.Read != "" {
			var ok bool
			if rows, ok = seen[prior.Version]; !ok {
				before, e := a.openIME(ctx, b, prior)
				if e != nil {
					if !imeSourceRestricted(e) || b.proof.stale {
						return e
					}
					v.Partial = true
					prior = IMERef{}
				} else {
					rows = before.Rows
					seen[prior.Version] = rows
				}
			}
		} else if prior.Read == "" {
			if prior.Version != 0 && v.Action != "summary" {
				v.Partial = true
			}
			prior = IMERef{}
		}
		batch, e := a.dictionaryBatch(ctx, b, r, events, rows)
		if e != nil {
			if b.proof.stale {
				return ErrConflict
			}
			if imeSourceRestricted(e) || errors.Is(e, ErrNotFound) {
				v.Partial = true
				continue
			}
			return e
		}
		for i, item := range batch.Items {
			switch item.State {
			case "adopted":
				v.Counts.Adopted++
			case "pending":
				v.Counts.Pending++
			case "held":
				v.Counts.Held++
			case "rejected":
				v.Counts.Rejected++
			default:
				return ErrStorage
			}
			if v.Action == "summary" || v.Action == "find" && !a.matchesTerm(v.plan, item.Text, item.Code) || v.Action == "conflicts" && len(item.Relations) == 0 {
				continue
			}
			ref := a.candidateRef(v.plan, b.ref(v.Version), batch, i+1)
			switch v.Action {
			case "focus":
				if ref != v.plan.focus {
					continue
				}
			case "held", "pending", "rejected":
				if item.State != v.Action {
					continue
				}
			}
			var review string
			if batch.Store != "" && item.State != "adopted" {
				suggestion := imeSuggestion{IMEInput: batch.IMEInput, ID: batch.ID, Item: i + 1, Read: batch.Read, Store: batch.Store, Against: b.ref(v.Version), Revision: batch.Revision}
				review = a.reviewToken(v.plan, suggestion)
				if review == "" {
					return ErrStorage
				}
			}
			v.Candidates = append(v.Candidates, DictionaryCandidate{Review: review, IMECandidate: item, Ref: ref, Item: i + 1, Batch: batch.ID, Mode: r.Mode, Against: prior.Version})
		}
	}
	return nil
}

func (a *App) candidateRef(p dictionaryPlan, base IMERef, batch IMECandidates, item int) string {
	return a.dictionaryRef(p, base, []any{batch.ID, batch.Selection, batch.Read, batch.Store, batch.Revision, item})
}
