package archive

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"slices"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

// 首份沿用会话号。增量按完整版本找回，前缀只缩小枚举范围，读取时仍查完整会话和来源。
func (r Ref) prefix() string { return "D" + r.ID[1:31] + "-" }
func (r Ref) slot(later bool) string {
	if later {
		return r.prefix() + r.Version
	}
	return r.ID
}

func (r Ref) write(root string, later bool) local.SourceWrite {
	w := local.SourceWrite{Operation: r.operation(), Root: root, Record: r.Scope(), Path: r.path()}
	if later {
		w.Alongside = w.Operation
		// 增量证据和写入意图分区同号，缺失映射时可从已登记的文件操作发现孤项。
		w.Operation = r.slot(true)
		w.Path = r.Source + "/" + r.ID + "/V" + r.Version + ".md"
	}
	return w
}

// 调用方持有提交锁。查某一版时不跟随“最新”指针，也不把已登记过的文件当成未开始。
func (a *Archive) locate(ref Ref) (local.Snapshot, bool, error) {
	if ref.Scope() == "" {
		return local.Snapshot{}, false, ErrUnverified
	}
	first, err := a.data.ReadSnapshot("archive", ref.ID)
	if errors.Is(err, os.ErrNotExist) {
		if !a.data.UnusedWrite(ref.operation()) || !a.data.UnusedWrite(ref.write("", true).Operation) {
			return local.Snapshot{}, false, ErrUnverified
		}
		return local.Snapshot{}, false, ErrPending
	}
	var head confirmation
	if err != nil || json.Unmarshal(first.Body, &head) != nil || head.Delta != nil || !head.Ref.sameConversation(ref) || !hashID.MatchString(head.Ref.Version) {
		return local.Snapshot{}, false, ErrUnverified
	}
	if head.Ref == ref {
		return first, false, nil
	}
	s, err := a.data.ReadSnapshot("archive", ref.slot(true))
	if errors.Is(err, os.ErrNotExist) && a.data.UnusedWrite(ref.write("", true).Operation) {
		return local.Snapshot{}, true, ErrPending
	}
	if err != nil {
		return local.Snapshot{}, true, ErrUnverified
	}
	return s, true, nil
}

func (r Ref) sameConversation(other Ref) bool {
	return r.Source == other.Source && r.Collection == other.Collection && r.ID == other.ID
}

// 私有增量只保存本版特有的正文。已选输入或已经返回给读者的切片不能被清空。
func (e evidence) compact() evidence {
	if e.Delta != nil {
		e.Input.Messages = slices.Clone(e.Input.Messages)
		for i, part := range e.Delta.Order {
			if part.From != "" {
				e.Input.Messages[i].Text = ""
			}
		}
	}
	return e
}

// 核对清单与指定版本的消息身份。磁盘上复用项不应含正文，恢复后须逐条验证内容。
func (d *delta) valid(ref Ref, in Input, sparse bool) bool {
	if d == nil {
		return true
	}
	if len(d.Order) != len(in.Messages) || len(d.Order) == 0 || len(d.Order) > MaxMessages || !hashID.MatchString(d.First) || d.First == ref.Version ||
		!hashID.MatchString(d.Basis) || d.Basis == ref.Version || (d.Relation != "append" && d.Relation != "parallel") {
		return false
	}
	for i, part := range d.Order {
		switch part.Change {
		case "same", "moved":
			if part.From == "" {
				return false
			}
		case "added", "revised":
		default:
			return false
		}
		if !hashID.MatchString(part.Version) || part.From != "" && (!hashID.MatchString(part.From) || part.From == ref.Version) {
			return false
		}
		if (part.From == "") != (part.Position == 0) || part.Position < 0 || part.Position > MaxMessages {
			return false
		}
		m := in.Messages[i]
		if sparse && part.From != "" {
			if m.Text != "" {
				return false
			}
		} else if messageVersion(ref.ID, m) != part.Version || m.Text == "" {
			return false
		}
	}
	return true
}

// 只核对落盘的这一份，不沿引用递归。回执绑定阅读版和操作号，外部批注不参与校验。
func (a *Archive) stored(s local.Snapshot, key string) (evidence, error) {
	var e evidence
	if json.Unmarshal(s.Body, &e, json.RejectUnknownMembers(true)) != nil || !validSchema(e.Schema, e.Delta) || e.Ref.Scope() == "" || e.Ref.slot(e.Delta != nil) != key ||
		!hashID.MatchString(e.Write.Root) || e.Write != e.Ref.write(e.Write.Root, e.Delta != nil) || !e.Delta.valid(e.Ref, e.Input, true) {
		return evidence{}, ErrUnverified
	}
	if e.Delta == nil {
		if ref, err := Identify(e.Input); err != nil || ref != e.Ref {
			return evidence{}, ErrUnverified
		}
	}
	switch s.Revision {
	case 1:
		if e.CompletedBy != "" || e.File != (local.Baseline{}) {
			return evidence{}, ErrUnverified
		}
	case 2:
		if !grantID.MatchString(e.CompletedBy) || !hashID.MatchString(e.File.Identity) || !a.data.MatchesPublication(e.Write, e.File, e.CompletedBy, e.body()) {
			return evidence{}, ErrUnverified
		}
	default:
		return evidence{}, ErrUnverified
	}
	return e, nil
}

func validSchema(schema int, d *delta) bool {
	return schema == currentSchema || schema == 3 || (schema == 1 || schema == 2) && d == nil
}

// 读权只覆盖请求中的版本。按内容版本从正文所在的已完成记录取回精确匹配项，
// 不能把其他版的文字、临时位置或当前磁盘正文带入本版。
func (a *Archive) load(ctx context.Context, ref Ref) (evidence, error) {
	if err := ctx.Err(); err != nil {
		return evidence{}, err
	}
	s, later, err := a.locate(ref)
	if err != nil {
		return evidence{}, err
	}
	e, err := a.stored(s, ref.slot(later))
	if err != nil || e.Ref != ref {
		return evidence{}, ErrUnverified
	}
	if err := ctx.Err(); err != nil {
		return evidence{}, err
	}
	if !later {
		return e, nil
	}
	return a.restore(ctx, e)
}

// 直接按版本和原始序号找正文。每份出处只读一次，不能为每条引用重复解码首版。
func (a *Archive) restore(ctx context.Context, e evidence) (evidence, error) {
	ref := e.Ref
	origins := map[string][]int{}
	for i, m := range e.Delta.Order {
		if m.From != "" {
			origins[m.From] = append(origins[m.From], i)
		}
	}
	for version, indices := range origins {
		if err := ctx.Err(); err != nil {
			return evidence{}, err
		}
		source := ref
		source.Version = version
		key := source.slot(version != e.Delta.First)
		part, err := a.data.ReadSnapshot("archive", key)
		if err != nil {
			return evidence{}, ErrUnverified
		}
		old, err := a.stored(part, key)
		if err != nil || old.Ref != source || old.CompletedBy == "" || old.Write.Root != e.Write.Root {
			return evidence{}, ErrUnverified
		}
		for _, i := range indices {
			origin := e.Delta.Order[i]
			if origin.Position < 1 || origin.Position > len(old.Input.Messages) {
				return evidence{}, ErrUnverified
			}
			m := old.Input.Messages[origin.Position-1]
			if m.Position != origin.Position || m.Text == "" || messageVersion(ref.ID, m) != origin.Version {
				return evidence{}, ErrUnverified
			}
			e.Input.Messages[i].Text = m.Text
		}
	}
	if actual, err := Identify(e.Input); err != nil || actual != ref || !e.Delta.valid(ref, e.Input, false) {
		return evidence{}, ErrUnverified
	}
	if err := ctx.Err(); err != nil {
		return evidence{}, err
	}
	return e, nil
}

// 仅枚举本会话的部分标识，再由调用者逐条核对完整身份。每次文件写入必须先有
// 同号证据。反过来只有证据时，可能还没有开始操作文件。
func (a *Archive) versionSlots(ref Ref) ([]string, error) {
	evidenceIDs, err := a.data.SnapshotIDsWithPrefix("archive", ref.prefix())
	if err != nil {
		return nil, ErrUnverified
	}
	writes, err := a.data.SnapshotIDsWithPrefix("writes", ref.prefix())
	if err != nil {
		return nil, ErrUnverified
	}
	for _, id := range writes {
		if _, ok := slices.BinarySearch(evidenceIDs, id); !ok {
			return nil, ErrUnverified
		}
	}
	return evidenceIDs, nil
}

// 先前已有文件回执时按实际决定补齐映射，不能把同一原话当成本次新增。
// 尚无回执时保留原计划，只有和它争用同一新原话的版本需要等待。
func (a *Archive) reconcile(ctx context.Context, old *evidence) error {
	if old.CompletedBy != "" {
		return nil
	}
	if old.Delta != nil {
		restored, err := a.restore(ctx, *old)
		if err != nil {
			return err
		}
		*old = restored
	}
	return a.recordPublished(ctx, old, old.body())
}

// 仅在收到同会话的另一份获准输入时扫描其历史。原样重导和按版读取无需枚举。
// 首份未完成时不能另立会话起点。增量未完成时不据它推断版本关系。
func (a *Archive) history(ctx context.Context, r SaveRequest, ref Ref) (*delta, error) {
	keys, err := a.versionSlots(ref)
	if err != nil {
		return nil, err
	}
	s, err := a.data.ReadSnapshot("archive", ref.ID)
	if errors.Is(err, os.ErrNotExist) && len(keys) == 0 {
		return nil, nil
	}
	if err != nil {
		return nil, ErrUnverified
	}
	first, err := a.stored(s, ref.ID)
	if err != nil || !first.Ref.sameConversation(ref) || first.Ref == ref {
		return nil, ErrUnverified
	}
	if first.Write.Root != r.Root {
		return nil, ErrConflict
	}
	if err := a.reconcile(ctx, &first); err != nil {
		return nil, err
	}
	if first.CompletedBy == "" {
		return nil, ErrConflict
	}
	c := compareVersions(ref, r.Input)
	c.plan.First = first.Ref.Version
	c.consider(first.Ref, first.Input, nil)
	wanted := make(map[string]bool, len(c.plan.Order))
	for _, part := range c.plan.Order {
		wanted[part.Version] = true
	}
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s, err := a.data.ReadSnapshot("archive", key)
		if err != nil {
			return nil, ErrUnverified
		}
		old, err := a.stored(s, key)
		if err != nil || !old.Ref.sameConversation(ref) || old.Ref == ref || old.Delta == nil || old.Delta.First != first.Ref.Version {
			return nil, ErrUnverified
		}
		if old.Write.Root != r.Root {
			return nil, ErrConflict
		}
		if err := a.reconcile(ctx, &old); err != nil {
			return nil, err
		}
		if old.CompletedBy != "" {
			c.consider(old.Ref, old.Input, old.Delta)
			continue
		}
		for _, part := range old.Delta.Order {
			if part.From == "" && wanted[part.Version] {
				return nil, ErrConflict
			}
		}
	}
	return &c.plan, nil
}
