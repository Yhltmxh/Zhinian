package app

import (
	"context"
	"slices"

	"github.com/Yhltmxh/Zhinian/internal/ime"
)

// 接收草稿时用 s 加来源号前缀和本页临时号区分新增建议行，移除前缀或出处任一项均拒绝。
// 已存建议沿用原版私有出处，不能用其他候选的凭据换掉。独立手填行不按文字猜测来源。
type imeDraftRow struct {
	// edit 只由已签收的本机待办提供，不受页面行号或进程临时票影响。
	edit string
	// Row 只把手填和建议共用的词条值交给 ime 校验。出处另由 app 核对。
	ime.Row
	origin string
}

// 保留原版编号。新增行只在本次接收中分配稳定号。应用内复制已有的建议行必须以原行号为凭。
func (a *App) draftRows(b imeBook, cmd IMEPrepare, grant string, original IMEOpened, in []imeDraftRow) ([]ime.Row, []imeOrigin, error) {
	prior := b.protectedIDs()
	known := make(map[string]string)
	sources := make(map[string]imeOrigin)
	retained := make(map[string]bool)
	for _, r := range original.Rows {
		known[r.ID] = r.Kind
	}
	for _, o := range original.origins {
		sources[o.Row] = o
	}
	rows := make([]ime.Row, len(in))
	var origins []imeOrigin
	for i, input := range in {
		row, token := input.Row, input.origin
		id := row.ID
		origin, protected := sources[id]
		switch {
		case known[id] != "":
			if known[id] != row.Kind || protected && token != id || !protected && token != "" {
				return nil, nil, ErrInvalid
			}
			retained[id] = true
		case len(id) == 65 && id[0] == 's':
			if len(token) < 32 || id[1:33] != token[:32] || !commandKey.MatchString(id[33:]) {
				return nil, nil, ErrDenied
			}
			if old, ok := sources[token]; ok {
				origin = old
			} else {
				q, err := a.readTicket(token)
				if err != nil {
					return nil, nil, err
				}
				if cmd.RebuildEmpty || cmd.RebuildFrom != 0 || q.Against != original.IMERef {
					return nil, nil, ErrConflict
				}
				origin = imeOrigin{Suggestion: q, Version: cmd.Base + 1}
			}
			protected = true
			row.ID = checksum([]byte(grant + "\x00" + id))[:32]
		default:
			if token != "" || prior[id] {
				return nil, nil, ErrDenied
			}
			// 非法手填编号照常交给词表校验器按行定位。
			if commandKey.MatchString(id) {
				row.ID = checksum([]byte(grant + "\x00" + id))[:32]
			}
		}
		if input.edit != "" {
			if !digestID.MatchString(input.edit) || known[id] != "" {
				return nil, nil, ErrInvalid
			}
			row.ID = editRowID(input.edit)
			if prior[row.ID] || known[row.ID] != "" {
				return nil, nil, ErrConflict
			}
		}
		if protected {
			origin.Row = row.ID
			origins = append(origins, origin)
		}
		rows[i] = row
	}
	// 整版受限行只能明确排除。静默删行会让后续发布绕开该行的原件限制。
	for id := range sources {
		if !retained[id] {
			return nil, nil, ErrDenied
		}
	}
	return rows, origins, nil
}

// 手填行可在确认后保留短码冲突。建议和副本即使经过编辑也须先解决同码，再交付保存。
func suggestionConflict(rows []ime.Row, origins []imeOrigin, p ime.Result) bool {
	if !p.NeedsKeep() || len(origins) == 0 {
		return false
	}
	derived := make(map[string]bool, len(origins))
	for _, o := range origins {
		derived[o.Row] = true
	}
	for _, n := range p.Notices {
		if (n.Reason == "shortcut" || n.Reason == "cross") && (derived[rows[n.Line-1].ID] || derived[rows[n.Related-1].ID]) {
			return true
		}
	}
	return false
}

// 每份原建议只记一次采用。副本可单独改音和排除，原版本的行按第一次采用时的事实核实。
// 预览后如果另一页作出新决定，即使审批修订未变也要撤销原确认。
func (a *App) traceRows(ctx context.Context, b imeBook, rows []ime.Row, origins []imeOrigin, version uint64) ([]IMETrace, []imeAdoption, error) {
	if len(origins) == 0 {
		return nil, nil, nil
	}
	if len(origins) > len(rows) {
		return nil, nil, ErrStorage
	}
	byID := make(map[string]ime.Row, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}
	type choice struct {
		batch string
		item  int
	}
	selected := make(map[choice]bool)
	var traces []IMETrace
	var uses []imeAdoption
	var events []imeDecisionRecord
	var err error
	if version > b.revision() {
		events, err = a.reviewLog()
		if err != nil {
			return nil, nil, err
		}
	}
	next := make(map[string]uint64)
	for _, o := range origins {
		q := o.Suggestion
		checked, err := a.verifySuggestion(ctx, b, q)
		if err != nil {
			return nil, nil, err
		}
		if q.Item < 1 || q.Item > len(checked.batch.Items) || o.Version == 0 || o.Version > version {
			return nil, nil, ErrStorage
		}
		c := checked.batch.Items[q.Item-1]
		row := byID[o.Row]
		if row.Kind != c.Kind {
			return nil, nil, ErrInvalid
		}
		delete(byID, o.Row)
		traces = append(traces, IMETrace{Row: o.Row, ID: q.ID, Item: q.Item, Mode: q.Mode, Text: c.Text, Code: c.Code, Source: checked.fields[c.Field-1].Text})
		match := func(use imeAdoption) bool { return use.Batch == q.ID && use.Item == q.Item }
		if o.Version <= b.revision() {
			if !slices.ContainsFunc(b.index.Entries[o.Version-1].Adopted, match) {
				return nil, nil, ErrStorage
			}
			continue
		}
		if row.Selected {
			selected[choice{q.ID, q.Item}] = true
		}
		revision, err := b.pendingItem(q, checked, events)
		if err != nil {
			return nil, nil, err
		}
		if !slices.ContainsFunc(uses, match) {
			next[q.ID]++
			uses = append(uses, imeAdoption{Batch: q.ID, Item: q.Item, Revision: revision + next[q.ID]})
		}
	}
	// 新采用至少有一个选中的派生行。允许排除原行并仅选副本，已落版的行仍可全部排除。
	for _, use := range uses {
		if !selected[choice{use.Batch, use.Item}] {
			return nil, nil, ErrInvalid
		}
	}
	if err := a.confirmProof(ctx, b); err != nil {
		return nil, nil, err
	}
	return traces, uses, nil
}

func (a *App) confirmDraft(ctx context.Context, b imeBook, d *imeSelection) error {
	if _, err := a.editSource(ctx, b, d.prepare); err != nil {
		return err
	}
	_, uses, err := a.traceRows(ctx, b, d.rows, d.origins, b.revision()+1)
	if err != nil {
		return err
	}
	if !slices.Equal(uses, d.adopted) || a.imeDraft != d {
		return ErrConflict
	}
	return nil
}
