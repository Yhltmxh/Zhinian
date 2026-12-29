package archive

import "slices"

// Branch 记录导出可核对的选择与缺口。消息树由每条 Message 的 Parent 表达。
type Branch struct {
	// Tip 是选定路径的末条消息键。无法核实时为空，不能猜第一条或最后一条。
	Tip string `json:"tip"`
	// Declared 保留仍能定位到的导出末条。路径不完整时仅供手工核对，不能作为 Tip。
	Declared string `json:"declared,omitzero"`
	// Gaps 保存无法接上的原始节点线索。缺项不等同于删除。
	Gaps []Gap `json:"gaps,omitempty"`
}

// Gap 是来源声明与可见消息树之间的一处断点。不能按它拼接消息。
type Gap struct {
	// Message 指向已知一侧的消息。空起点或当前节点缺失时为空。
	Message string `json:"message"`
	// Relation 指明断点在父节点、子节点或当前路径。
	Relation string `json:"relation"`
	// Node 保留来源节点键。节点和消息可能使用不同标识。
	Node string `json:"node"`
}

// Selected 只返回可核实的单条路径。分支未知或缺上下文时不交出猜测的对话。
func (in Input) Selected() []Message {
	if _, err := Identify(in); err != nil {
		return nil
	}
	if in.Branch == nil {
		return slices.Clone(in.Messages)
	}
	tip := in.Branch.Tip
	var path []Message
	for _, m := range slices.Backward(in.Messages) {
		if m.Key == tip {
			path = append(path, m)
			tip = m.Parent
		}
	}
	slices.Reverse(path)
	return path
}

// 只接受父在子前的有序清单。额外声明必须反映分叉或缺口，防止给相同单路径制造两个身份。
func (in Input) validPath() bool {
	seen := make(map[string]string, len(in.Messages))
	// 同一个长消息键可能被大量短边引用。先用字节下界限量，完整编码后再按实际长度判定。
	budget := maxEvidence
	linear := true
	previous := ""
	for _, m := range in.Messages {
		budget -= len(m.Parent) + len(m.Key) + len(m.Text)
		if _, exists := seen[m.Key]; exists || budget < 0 {
			return false
		}
		if _, exists := seen[m.Parent]; m.Parent != "" && !exists {
			return false
		}
		linear = linear && m.Parent == previous
		seen[m.Key] = m.Parent
		previous = m.Key
	}
	b := in.Branch
	if b == nil {
		return linear
	}
	if in.Source != "chatgpt" || linear && len(b.Gaps) == 0 {
		return false
	}
	leaf := func(key string) bool {
		_, exists := seen[key]
		return exists && !slices.ContainsFunc(in.Messages, func(m Message) bool { return m.Parent == key })
	}
	if b.Tip != "" {
		return b.Declared == "" && len(b.Gaps) == 0 && leaf(b.Tip)
	}
	if b.Declared != "" && !leaf(b.Declared) {
		return false
	}
	// 一份导出只声明一个当前节点，要么仍可定位，要么留一处缺口。
	current := b.Declared != ""
	for _, gap := range b.Gaps {
		parent, found := seen[gap.Message]
		budget -= len(gap.Message) + len(gap.Node) + len(gap.Relation)
		if budget < 0 || !label(gap.Node) || gap.Message != "" && !found {
			return false
		}
		switch gap.Relation {
		case "parent":
			if !found || parent != "" {
				return false
			}
		case "child":
			// 空起点也可声明一个缺失的子节点。
		case "current":
			if current || gap.Message != "" {
				return false
			}
			current = true
		default:
			return false
		}
	}
	return true
}
