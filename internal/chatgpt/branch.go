package chatgpt

import (
	"cmp"
	"encoding/json/v2"
	"maps"
	"slices"
	"strings"

	"github.com/Yhltmxh/Zhinian/internal/archive"
)

func validKey(key string) bool {
	return !blank(key) && len(key) <= 4096 && !strings.ContainsRune(key, 0)
}

// 图中节点键用于核对指向，独立的消息键用于留存证据。允许开头有一个空的占位节点。
func (c conversation) nodes(ids []string) (map[string]archive.Message, map[string]string, issue) {
	messages := make(map[string]archive.Message, len(ids))
	parents := make(map[string]string, len(ids))
	seen := map[string]bool{}
	placeholder := false
	for _, id := range ids {
		n := c.Mapping[id]
		if id != n.ID || !validKey(id) || len(n.Message) == 0 {
			return nil, nil, invalid
		}
		if n.Parent.Kind() != 'n' {
			var parent string
			if len(n.Parent) == 0 {
				return nil, nil, unmatched
			}
			if json.Unmarshal(n.Parent, &parent) != nil || !validKey(parent) {
				return nil, nil, invalid
			}
			parents[id] = parent
		}
		if n.Message.Kind() == 'n' {
			if parents[id] != "" || placeholder {
				return nil, nil, unmatched
			}
			placeholder = true
			continue
		}
		m, reason := readMessage(n.Message)
		if reason != complete {
			return nil, nil, reason
		}
		if !validKey(m.Key) || seen[m.Key] {
			return nil, nil, invalid
		}
		seen[m.Key] = true
		messages[id] = m
	}
	return messages, parents, complete
}

// sequence 只接上父子均可核实的边。按消息键排同级，不因包装字段顺序改变证据版本。
func (c conversation) sequence(in *archive.Input) issue {
	ids := slices.Sorted(maps.Keys(c.Mapping))
	messages, parents, why := c.nodes(ids)
	if why != complete {
		return why
	}
	byKey := func(x, y string) int { return cmp.Compare(messages[x].Key, messages[y].Key) }
	slices.SortFunc(ids, byKey)
	linked := map[string]bool{}
	edges := map[string][]string{}
	var branch archive.Branch
	for _, id := range ids {
		n := c.Mapping[id]
		slices.Sort(n.Children)
		for j, child := range n.Children {
			if !validKey(child) {
				return invalid
			}
			if j > 0 && n.Children[j-1] == child {
				return unmatched
			}
			if parents[child] != id {
				branch.Gaps = append(branch.Gaps, archive.Gap{Message: messages[id].Key, Relation: "child", Node: child})
				continue
			}
			linked[child] = true
			edges[id] = append(edges[id], child)
		}
		slices.SortFunc(edges[id], byKey)
	}

	// 缺少上文的消息从新的可见起点开始，不会落到上一条可见消息之后。
	var queue []string
	for _, id := range ids {
		if !linked[id] {
			queue = append(queue, id)
			if parent := parents[id]; parent != "" {
				branch.Gaps = append(branch.Gaps, archive.Gap{Message: messages[id].Key, Relation: "parent", Node: parent})
			}
		}
	}
	roots := len(queue)
	leaves := 0
	for i := 0; i < len(queue); i++ {
		id := queue[i]
		queue = append(queue, edges[id]...)
		m, ok := messages[id]
		if !ok {
			continue
		}
		if len(edges[id]) == 0 {
			leaves++
		}
		if linked[id] {
			m.Parent = messages[parents[id]].Key
		}
		m.Position = len(in.Messages) + 1
		in.Messages = append(in.Messages, m)
	}
	// 环中的消息没有可信起点。
	if len(queue) != len(ids) {
		return unmatched
	}
	if c.Current != "" {
		if !validKey(c.Current) {
			return invalid
		}
		tip, ok := messages[c.Current]
		if !ok || len(edges[c.Current]) != 0 {
			branch.Gaps = append(branch.Gaps, archive.Gap{Relation: "current", Node: c.Current})
		} else if roots == 1 && len(branch.Gaps) == 0 {
			branch.Tip = tip.Key
		} else {
			// 另一支有缺口时仍保留导出的消息选择，不能把不同选择误作同一快照。
			branch.Declared = tip.Key
		}
	}
	if leaves > 1 || len(branch.Gaps) > 0 {
		in.Branch = &branch
	}
	return complete
}
