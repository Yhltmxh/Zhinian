package library

import (
	"crypto/rand"
	"slices"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

// binding 保留单份笔记的连续身份。只由主库所有者在私有区更新，不能从现存正文推断助手归属。
type binding struct {
	// Key 是私有记录的稳定编号，首次发现时随机生成，不随路径移动。
	Key string `json:"key"`
	// Stable 记录第一次可确认的 zn_id，不能据后来修改过的属性重绑旧引用。
	Stable string `json:"stable,omitzero"`
	// Path 是最后确认的位置。
	Path string `json:"path"`
	// Previous 保留最近一次已确认移动的旧相对路径。
	Previous string `json:"previous,omitzero"`
	// Seen 是上次发现的文件身份与完整摘要。
	Seen local.Baseline `json:"seen"`
	// Continuity 在发现移动、同名换入、外改或失联后恢复时更新。旧选择不能因移回而复活。
	Continuity string `json:"continuity,omitzero"`
	// Written 仅由实际助手写入回执建立。缺失时永不自动更新。
	Written local.Baseline `json:"written,omitzero"`
	// Protection 非空后必须持续保留，重新同意一次也不清除。
	Protection string `json:"protection,omitzero"`
	// Issue 是尚未核实的迁移或编号变更。
	Issue string `json:"issue,omitzero"`
	// Missing 表示本次未能确认文件。记录和旧引用保留。
	Missing bool `json:"missing,omitzero"`
}

type observation struct {
	path string
	base local.Baseline
	meta Metadata
}

// 先统计整库再决定归属。先看到的副本不能抢走原文件的连续记录。
// 只有文件身份相同，或唯一编号另有路径或完整摘要印证时，才移动旧映射。
func reconcile(prior []binding, current []observation, set local.MarkdownSet) []binding {
	records := slices.Clone(prior)
	byFile := make(map[string]int, len(prior))
	byID := make(map[string][]int)
	oldDigest := make(map[string][]int)
	for i, b := range prior {
		byFile[b.Seen.Identity] = i
		if b.Stable != "" {
			byID[b.Stable] = append(byID[b.Stable], i)
		}
		oldDigest[b.Seen.Digest] = append(oldDigest[b.Seen.Digest], i)
		records[i].Missing = true
	}
	present := make(map[string]bool, len(current)+len(set.Unread))
	for _, identity := range set.Unread {
		present[identity] = true
	}
	ids := make(map[string]int)
	digests := make(map[string]int)
	for _, file := range current {
		present[file.base.Identity] = true
		ids[file.meta.ID]++
		digests[file.base.Digest]++
	}
	for _, file := range current {
		id := file.meta.ID
		duplicates := id != "" && ids[id] > 1
		index, known := byFile[file.base.Identity]
		candidates := byID[id]
		if !known && !set.Ambiguous && !duplicates && len(candidates) == 1 {
			old := prior[candidates[0]]
			if !present[old.Seen.Identity] && old.Issue == "" && (old.Path == file.path || old.Seen.Digest == file.base.Digest) {
				index, known = candidates[0], true
			}
		}
		if !known {
			b := binding{Key: rand.Text(), Path: file.path, Stable: id, Seen: file.base, Protection: "manual"}
			if id != "" || file.meta.Uncertain {
				b.Protection = "unknown"
			}
			if len(candidates) > 0 {
				b.Issue = "uncertain"
			} else if previous := oldDigest[file.base.Digest]; !set.Ambiguous && len(previous) == 1 && digests[file.base.Digest] == 1 && !present[prior[previous[0]].Seen.Identity] {
				b.Issue = "possible"
			}
			index = len(records)
			records = append(records, b)
		}
		b := &records[index]
		if index < len(prior) && (prior[index].Missing || b.Path != file.path || b.Seen != file.base) {
			b.Continuity = rand.Text()
		}
		b.observe(file, duplicates)
	}
	for i := range records {
		b := &records[i]
		if b.Missing && b.Protection == "" {
			b.Protection = "missing"
		}
	}
	return records
}

// 持续保护是独立事实。文件重新变回最后一次助手字节时，仍保留已发现的编辑或身份间断。
func (b *binding) observe(file observation, duplicate bool) {
	b.Missing = false
	switch {
	case duplicate:
		b.Issue = "duplicate"
	case file.meta.Uncertain || b.Stable != file.meta.ID:
		b.Issue = "identity"
	}
	if b.Seen.Digest != file.base.Digest {
		b.Protection = "edited"
	} else if b.Protection == "" {
		switch {
		case b.Written == (local.Baseline{}):
			b.Protection = "unknown"
		case b.Written != file.base || b.Issue != "":
			b.Protection = "identity"
		}
	}
	if b.Path != file.path {
		b.Previous, b.Path = b.Path, file.path
	}
	b.Seen = file.base
}
