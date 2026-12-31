package app

import (
	"context"

	"github.com/Yhltmxh/Zhinian/internal/ime"
)

// 首次签收只允许从刚核实过的集合中选一个对象。不能把查找无匹配、失权或拒绝转成手填。
func (a *App) editTarget(b imeBook, v DictionaryView, c EditCommand) (editData, error) {
	change := c.Change
	if v.Head != b.status.Head || v.Version != b.revision() || v.Status != "ok" && v.Status != "absent" || v.Change.Action != change.Action || v.Change.Kind != change.Kind {
		return editData{}, ErrConflict
	}
	d := editData{Base: b.ref(v.Version), Action: change.Action, Kind: change.Kind}
	switch change.Action {
	case "add":
		if c.Target != "" || v.Action != "add" || change.Kind != "word" && change.Kind != "phrase" {
			return editData{}, ErrInvalid
		}
		d.Text, d.Code = &change.Text, &change.Code
		return d, nil
	case "text":
		if change.Code != "" {
			return editData{}, ErrInvalid
		}
		d.Text = &change.Text
	case "code":
		if change.Text != "" {
			return editData{}, ErrInvalid
		}
		d.Code = &change.Code
	case "exclude", "restore", "copy", "adopt":
		if change.Text != "" || change.Code != "" {
			return editData{}, ErrInvalid
		}
	default:
		return editData{}, ErrInvalid
	}
	for _, entry := range v.Entries {
		if entry.Ref != c.Target {
			continue
		}
		if d.Kind != "" && entry.Kind != d.Kind || change.Action == "adopt" || change.Action == "exclude" && !entry.Selected || change.Action == "restore" && entry.Selected {
			return editData{}, ErrInvalid
		}
		d.Row, d.Kind = entry.ID, entry.Kind
		return d, nil
	}
	for _, item := range v.Candidates {
		if item.Ref != c.Target {
			continue
		}
		if item.State != "pending" || item.Review == "" || d.Kind != "" && item.Kind != d.Kind || d.Action == "exclude" || d.Action == "restore" {
			return editData{}, ErrConflict
		}
		s, err := a.reviewScope(c.Session, item.Review)
		if err != nil {
			return editData{}, err
		}
		if err = a.checkReviewScope(b, s); err != nil {
			return editData{}, err
		}
		d.Suggestion, d.Kind = &s.Origin, item.Kind
		return d, nil
	}
	return editData{}, ErrDenied
}

// 投影只在本次调用内存在，整表永不写入待办。使用同一套来源校验和行编号规则。
type editProjection struct {
	view     DictionaryEdit
	original IMEOpened
	rows     []ime.Row
	origins  []imeOrigin
	adopted  []imeAdoption
}

func (a *App) projectEdit(ctx context.Context, b imeBook, e editEvent) (editProjection, error) {
	s := e.status(b)
	if s.State != "pending" {
		return editProjection{}, ErrConflict
	}
	d := e.Data
	base := IMEPrepare{Base: d.Base.Version, Read: d.Base.Read}
	original, err := a.editSource(ctx, b, base)
	if err != nil {
		return editProjection{}, err
	}
	v := DictionaryEdit{Head: b.status.Head, EditStatus: s, Action: d.Action}
	in, pos, err := a.patchRows(ctx, b, e, original, &v)
	if err != nil {
		return editProjection{}, err
	}
	// 只有服务器分配的待办号参与新增行编号，使接手或重启后的同一份差异可复核。
	rows, origins, err := a.draftRows(b, base, "G"+e.ID, original, in)
	if err != nil {
		return editProjection{}, err
	}
	traces, uses, err := a.traceRows(ctx, b, rows, origins, b.revision()+1)
	if err != nil {
		return editProjection{}, err
	}
	after := rows[pos]
	v.After = &after
	for i := range traces {
		if traces[i].Row == after.ID {
			v.Trace = &traces[i]
			break
		}
	}
	p := ime.Preview(b.revision()+1, rows)
	v.Errors = p.Errors
	for _, n := range p.Notices {
		v.Conflicts = append(v.Conflicts, EditConflict{Notice: n, Left: rows[n.Line-1], Right: rows[n.Related-1]})
	}
	v.Blocked = len(p.Errors) != 0 || suggestionConflict(rows, origins, p) || v.Before != nil && *v.Before == after
	v.Keep = p.NeedsKeep() && !v.Blocked
	if len(p.Errors) == 0 {
		diff := ime.Diff(original.Rows, rows)
		v.Changes = &diff
	}
	// 查重提示相对整版中的其他选用行，不与原行本身重复比较。
	rest := make([]ime.Row, 0, len(rows)-1)
	rest = append(rest, rows[:pos]...)
	rest = append(rest, rows[pos+1:]...)
	if checks, ok := ime.Review(rest, []ime.Row{after}); ok {
		v.Polyphonic = checks[0].Polyphonic
		if after.Selected {
			for _, r := range checks[0].Relations {
				line := r.Related
				if line > pos {
					line++
				}
				other := rows[line-1]
				v.Relations = append(v.Relations, IMERelation{Reason: r.Reason, Line: line, Text: other.Text, Code: other.Code})
			}
		}
	}
	v.Check = editDigest(v)
	if v.Check == "" {
		return editProjection{}, ErrStorage
	}
	return editProjection{view: v, original: original, rows: rows, origins: origins, adopted: uses}, a.confirmProof(ctx, b)
}

func (a *App) patchRows(ctx context.Context, b imeBook, e editEvent, original IMEOpened, v *DictionaryEdit) ([]imeDraftRow, int, error) {
	d := e.Data
	retained := map[string]bool{}
	for _, o := range original.origins {
		retained[o.Row] = true
	}
	in := make([]imeDraftRow, len(original.Rows))
	pos := -1
	for i, r := range original.Rows {
		in[i].Row = r
		if retained[r.ID] {
			in[i].origin = r.ID
		}
		if d.Row == r.ID {
			pos = i
		}
	}
	// 复制受限行时带上原行引用，由 draftRows 继承出处。原建议从已核实的结果中重取。
	var item imeDraftRow
	switch {
	case d.Row != "":
		if pos < 0 || d.Suggestion != nil || in[pos].Kind != d.Kind {
			return nil, 0, ErrConflict
		}
		before := in[pos].Row
		v.Before = &before
		item = in[pos]
		if d.Action == "copy" {
			pos = -1
			item.Selected = true
		}
	case d.Suggestion != nil:
		q := *d.Suggestion
		if q.Against != d.Base {
			return nil, 0, ErrConflict
		}
		checked, err := a.verifySuggestion(ctx, b, q)
		if err != nil {
			return nil, 0, err
		}
		events, err := a.reviewLog()
		if err != nil {
			return nil, 0, err
		}
		revision, err := b.pendingItem(q, checked, events)
		if err != nil || revision != q.Revision {
			return nil, 0, ErrConflict
		}
		candidate := checked.batch.Items[q.Item-1]
		if candidate.Kind != d.Kind {
			return nil, 0, ErrConflict
		}
		item.Row = ime.Row{Kind: d.Kind, Text: candidate.Text, Code: candidate.Code, Selected: true}
		item.origin = a.draftTicket(q)
		if item.origin == "" {
			return nil, 0, ErrStorage
		}
	case d.Action == "add" && d.Text != nil && d.Code != nil:
		item.Row = ime.Row{Kind: d.Kind, Selected: true}
	default:
		return nil, 0, ErrInvalid
	}
	if d.Text != nil {
		item.Text = *d.Text
	}
	if d.Code != nil {
		item.Code = *d.Code
	}
	if d.Action == "exclude" || d.Action == "restore" {
		item.Selected = d.Action == "restore"
	}
	if pos < 0 {
		pos = len(in)
		if pos >= ime.MaxRows {
			return nil, 0, ErrCapacity
		}
		item.edit = e.ID
		item.ID = e.ID[:32]
		if item.origin != "" {
			item.ID = "s" + item.origin[:32] + item.ID
		}
		in = append(in, item)
	} else {
		in[pos] = item
	}
	return in, pos, nil
}
