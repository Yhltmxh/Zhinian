package ime

// Change 对照同一选用行的原文和编码，行序变化不计作内容修改。
type Change struct {
	// Before 是起点版本中的选用行。
	Before Row `json:"before"`
	// After 是本次输出中的选用行。
	After Row `json:"after"`
}

// Difference 只比较整表替换时实际进出文件的行，排除的原文不会随差异交付。
type Difference struct {
	// Added 按本次选用行的次序列出新行和重新启用的行。
	Added []Row `json:"added"`
	// Changed 按本次次序列出修改前后。
	Changed []Change `json:"changed"`
	// Removed 按起点次序列出原来选中、本次不再选中的行。
	Removed []Row `json:"removed"`
	// Unchanged 按本次次序列出内容不变的行。
	Unchanged []Row `json:"unchanged"`
}

// Diff 对照两份校验通过的完整词表。调用者先核实比较起点，未知基准不得传空表代替。
func Diff(before, after []Row) Difference {
	old := make(map[string]Row, len(before))
	for _, row := range before {
		if row.Selected {
			old[row.ID] = row
		}
	}
	var d Difference
	for _, row := range after {
		if !row.Selected {
			continue
		}
		prior, ok := old[row.ID]
		switch {
		case !ok:
			d.Added = append(d.Added, row)
		case prior != row:
			d.Changed = append(d.Changed, Change{Before: prior, After: row})
		default:
			d.Unchanged = append(d.Unchanged, row)
		}
		delete(old, row.ID)
	}
	for _, row := range before {
		if _, missing := old[row.ID]; missing {
			d.Removed = append(d.Removed, row)
		}
	}
	return d
}
