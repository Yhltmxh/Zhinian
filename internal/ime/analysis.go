package ime

import "strings"

// NeedsKeep 表示保存或导出前需要用户明确保留短码冲突。同音或不同读音只作提示。
func (p Result) NeedsKeep() bool {
	for _, n := range p.Notices {
		if n.Reason == "shortcut" || n.Reason == "cross" {
			return true
		}
	}
	return false
}

// 只比较通过格式校验的勾选项。以原始类型、原文和编码判重复，不去掉拼音空格。
func duplicates(rows []Row) []Issue {
	type entry struct{ kind, text, code string }
	seen := make(map[entry]int)
	var issues []Issue
	for i, r := range rows {
		if !r.Selected {
			continue
		}
		key := entry{r.Kind, r.Text, r.Code}
		if line, ok := seen[key]; ok {
			issues = append(issues, Issue{Line: i + 1, Related: line, Field: "row", Reason: "duplicate"})
		} else {
			seen[key] = i + 1
		}
	}
	return issues
}

// 按行将每个同码组连到首行。第一条短码须覆盖此前所有同键词，之后只连首词，避免两两展开。
func analyze(rows []Row) []Notice {
	bySound := make(map[string]int)
	byWord := make(map[string]int)
	byShortcut := make(map[string]int)
	byKeys := make(map[string][]int)
	var notices []Notice
	for i, r := range rows {
		if !r.Selected {
			continue
		}
		line := i + 1
		report := func(other int, reason string) {
			if other > 0 {
				notices = append(notices, Notice{Line: line, Related: other, Reason: reason})
			}
		}
		first := func(group map[string]int, key string) int {
			related := group[key]
			if related == 0 {
				group[key] = line
			}
			return related
		}
		if r.Kind == "phrase" {
			previous := first(byShortcut, r.Code)
			report(previous, "shortcut")
			for _, other := range byKeys[r.Code] {
				report(other, "cross")
				if previous != 0 {
					break
				}
			}
			continue
		}
		report(first(bySound, r.Code), "homophone")
		report(first(byWord, r.Text), "reading")
		keys := strings.ReplaceAll(r.Code, " ", "")
		byKeys[keys] = append(byKeys[keys], line)
		report(byShortcut[keys], "cross")
	}
	return notices
}
