package ime

import (
	"slices"
	"strings"
)

// Finding 是一条待审词的本地检查结果。只作提示，不能代替整表保存校验。
type Finding struct {
	// Missing 为真时不参加重码比较，必须补齐再核对。
	Missing bool
	// Polyphonic 列出需要留意的常见多音字。没有命中也不能证明读音正确。
	Polyphonic string
	// Relations 的行号从 1 起，按已有整表和本批候选的顺序连续编号。
	Relations []Notice
}

// Review 用与手填相同的规则核对一批建议。before 来自获准阅读的保存版。
// 原建议没有词条编号。空码是唯一允许暂缺的值，其他格式错误使整批失效。
// 只在局部副本里模拟选用，以便用户在做决定之前看到已有冲突和批内冲突。
func Review(before, proposed []Row) ([]Finding, bool) {
	if len(before) > MaxRows || len(proposed) > MaxRows {
		return nil, false
	}
	notes := make([]Finding, len(proposed))
	rows := slices.Concat(before, proposed)
	for i, r := range proposed {
		field, reason := checkValue(r)
		if reason != "" && (r.Code != "" || field != "code") {
			return nil, false
		}
		notes[i].Missing = r.Code == ""
		rows[len(before)+i].Selected = !notes[i].Missing
		if r.Kind == "word" {
			notes[i].Polyphonic = readingHints(r.Text)
		}
	}

	// 两端都在候选内时，两条都需要提示，不能只在排在后面的那条上标错。
	add := func(line, other int, reason string) {
		if line > len(before) {
			n := &notes[line-len(before)-1]
			n.Relations = append(n.Relations, Notice{Line: line, Related: other, Reason: reason})
		}
	}
	// 整表预览只把同组关联到首行。逐项审阅要对照组内每行，避免首行完全重复掩盖其他重码。
	for i := len(before); i < len(rows); i++ {
		if !rows[i].Selected {
			continue
		}
		for j, other := range rows[:i] {
			if !other.Selected {
				continue
			}
			pair := []Row{other, rows[i]}
			if issues := duplicates(pair); len(issues) != 0 {
				add(i+1, j+1, issues[0].Reason)
				add(j+1, i+1, issues[0].Reason)
				continue
			}
			for _, n := range analyze(pair) {
				add(i+1, j+1, n.Reason)
				add(j+1, i+1, n.Reason)
			}
		}
	}
	return notes, true
}

// 仅提示常见歧义字，不查外部词典，不擅自替换拼音。
func readingHints(text string) string {
	const common = "重行长乐和得为着好还了都解藏单曾柏朝厦调会系应传省数场相中种发干"
	var hints []string
	for _, r := range text {
		if strings.ContainsRune(common, r) && !slices.Contains(hints, string(r)) {
			hints = append(hints, string(r))
		}
	}
	return strings.Join(hints, "、")
}
