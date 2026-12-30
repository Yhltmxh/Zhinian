package archive

// 一条消息的稳定内容与路径位置分开。视图顺序来自同位置的 Input.Messages。
type member struct {
	// Version 绑定会话、上游消息键、角色、原话与时间。
	Version string `json:"version"`
	// From 为空时正文保存在本版，否则直接指向存有该原话的版本。
	From string `json:"from,omitzero"`
	// Position 是 From 所指文件中的原序号，不能用本版或中间版本中的位置代替。
	Position int `json:"position,omitzero"`
	// Change 对比同一条消息在比照版本中的内容和父关系。
	Change string `json:"change"`
}

type delta struct {
	// First 关联首份对话文件，即使旧版文件内未标注指纹也能定位。
	First string `json:"first"`
	// Basis 是可比的已归档版本，不推断两次导出谁更晚。
	Basis string `json:"basis"`
	// Relation 只在完整单路径有严格前缀时标为追加，其他差异并列待核对。
	Relation string `json:"relation"`
	// Order 与证据消息一一对应，路径变化不重复保存原话。
	Order []member `json:"order"`
}

type comparison struct {
	input  Input
	plan   delta
	shared int
	same   int
}

// 调用方先经 Identify 拒绝含 NUL 的字段。父关系和局部序号只参与视图版本。
func messageVersion(id string, m Message) string {
	return fingerprint([]byte("message-v1\x00" + id + "\x00" + m.Key + "\x00" + m.Role + "\x00" + m.At + "\x00" + m.Text))
}

func compareVersions(ref Ref, in Input) *comparison {
	c := &comparison{input: in, plan: delta{Order: make([]member, len(in.Messages))}}
	for i, m := range in.Messages {
		c.plan.Order[i].Version = messageVersion(ref.ID, m)
	}
	return c
}

// 只比较同一会话已核实的不同版本。逐份保留最可比的一份和各条正文的直接出处，
// 不按文件时间判断先后，也不因一份快照缺消息删除先前证据。
func (c *comparison) consider(ref Ref, old Input, prior *delta) {
	in := c.input
	prefix := old.Branch == nil && in.Branch == nil && len(old.Messages) < len(in.Messages) &&
		old.Title == in.Title && old.Created == in.Created && old.ProjectKey == in.ProjectKey && old.ProjectName == in.ProjectName
	index := make(map[string]int, len(old.Messages))
	for i, m := range old.Messages {
		index[m.Key] = i
	}
	shared, same := 0, 0
	changes := make([]string, len(in.Messages))
	for i, m := range in.Messages {
		j, ok := index[m.Key]
		if !ok {
			changes[i] = "added"
			continue
		}
		shared++
		before := old.Messages[j]
		origin, position := ref.Version, before.Position
		var stamp string
		if prior == nil {
			stamp = messageVersion(ref.ID, before)
		} else {
			entry := prior.Order[j]
			stamp = entry.Version
			if entry.From != "" {
				origin, position = entry.From, entry.Position
			}
		}
		entry := &c.plan.Order[i]
		if entry.Version != stamp {
			prefix = false
			changes[i] = "revised"
			continue
		}
		// 正文可以来自另一份旧版。比照关系与复用出处互不替代。
		if entry.From == "" || origin < entry.From {
			entry.From, entry.Position = origin, position
		}
		if m.Parent != before.Parent {
			prefix = false
			changes[i] = "moved"
			continue
		}
		same++
		prefix = prefix && i == j
		changes[i] = "same"
	}
	prefix = prefix && shared == len(old.Messages)
	// 优先核对重合最多的消息键，避免较短的前缀把同键修订误判为追加。
	if shared < c.shared || shared == c.shared && same < c.same {
		return
	}
	if shared == c.shared && same == c.same && c.plan.Basis != "" {
		// 同样多的原话匹配时，优先采用完全相同的前缀。仍有多份只按指纹稳定排序。
		previousPrefix := c.plan.Relation == "append"
		if !prefix && previousPrefix || prefix == previousPrefix && ref.Version > c.plan.Basis {
			return
		}
	}
	c.shared, c.same = shared, same
	c.plan.Basis = ref.Version
	c.plan.Relation = "parallel"
	if prefix {
		c.plan.Relation = "append"
	}
	for i, change := range changes {
		c.plan.Order[i].Change = change
	}
}
