package archive

import "context"

// Citation 固定主库笔记所引的会话版本和其中一条消息。自身不包含读权或路径。
type Citation struct {
	// Conversation 是带来源和集合身份的本地会话号。
	Conversation string `json:"conversation"`
	// Version 对应当时的有序清单和分支，不随以后追加而前移。
	Version string `json:"version"`
	// Position 是这版内从 1 开始的原序号，不是页面显示顺序。
	Position int `json:"position"`
	// Mark 是该条消息的独立版本，用于发现抄错序号。
	Mark string `json:"mark"`
}

// Scope 仅供在签收清单内寻找精确版本。定位到清单后仍须核对许可和消息。
func (c Citation) Scope() string {
	return (Ref{ID: c.Conversation, Version: c.Version}).Scope()
}

// Quote 只返回所引消息。其余分支、相邻消息及磁盘批注不作为这条依据。
type Quote struct {
	// Title 是归档时的会话标题。
	Title string `json:"title"`
	// Role 保持来源记录的发言方。
	Role string `json:"role"`
	// Text 是消息原话，包含换行和空白。
	Text string `json:"text"`
	// At 缺失时不以导入时间填充。
	At string `json:"at"`
}

// Cite 只在原资料库仍连接且该版获准阅读时核对单条引用。
// 只核对挂载身份，不读取或改写资料库的 Markdown 文件。
func (a *Archive) Cite(ctx context.Context, ref Ref, c Citation) (Quote, error) {
	if c.Conversation != ref.ID || c.Version != ref.Version || c.Position < 1 || !hashID.MatchString(c.Mark) {
		return Quote{}, ErrInvalid
	}
	source, err := a.data.OpenSources("", false)
	if err != nil {
		return Quote{}, ErrUnverified
	}
	e, err := a.readable(ctx, ref)
	if err != nil {
		return Quote{}, err
	}
	if e.Write.Root != source.Identity() || c.Position > len(e.Input.Messages) {
		return Quote{}, ErrUnverified
	}
	m := e.Input.Messages[c.Position-1]
	if m.Position != c.Position || messageVersion(ref.ID, m) != c.Mark {
		return Quote{}, ErrUnverified
	}
	return Quote{Title: e.Input.Title, Role: m.Role, Text: m.Text, At: m.At}, nil
}
