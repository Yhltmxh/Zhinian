package policy

import (
	"context"
	"slices"
	"time"
)

// 一次临时资料接收开始就消费许可。接收期结束前仅可在原进程对本次输入作选择。
type intake struct {
	until time.Time
	used  bool
	// chatSeal 只允许原会话在有效预览下交回一次确认，内存中不存正文。
	chatSeal string
	// chatHead 在正文传回前拦截已经失效的预览。
	chatHead Head
}

// Grant 显示仍可撤销的决定及范围大小，不返回请求键、原文指纹和正文。
type Grant struct {
	// ID 用于明确选择撤销对象。
	ID string `json:"id"`
	// Action 说明这次决定允许的用途。
	Action Action `json:"action"`
	// Source 表示许可所属数据源。
	Source string `json:"source"`
	// Collection 表示来源下的本地集合。
	Collection string `json:"collection"`
	// Count 是覆盖的原文版本数。整库阅读只允许一个库，接收单次输入为 0。
	Count int `json:"count"`
	// IMEVersion 供用户区分词表的逐版许可。其他来源和临时接收不设值。
	IMEVersion uint64 `json:"imeVersion,omitzero"`
	// Expires 给模拟批准与单次派发标明失效时刻，按 Unix 秒计。
	Expires int64 `json:"expires,omitzero"`
	// Time 记录当时的决定时间，不用于选择最新版本。
	Time time.Time `json:"time"`
}

// Status 提供在同一修订下取得的权限清单，执行时仍须重新判定。
type Status struct {
	// usedKeys 仅供本地跨业务入口拒绝同键不同决定，不对外披露。
	usedKeys map[string]bool
	// Head 与下一条用户决定一起提交。
	Head Head `json:"head"`
	// Grants 按修订倒序列出有效决定，不含被后来阅读决定完全取代的条目。
	Grants []Grant `json:"grants"`
	// Restrictions 不属于允许执行的权限，只能通过专门的选样入口处理。
	Restrictions []Restriction `json:"-"`
	// 只在进程内关联清单与阅读许可，不能把版本指纹序列化给页面。
	// chatStores 保留被撤销的会话号，空许可只能查看仍获准的既有消息。
	chatStores map[string]string
	// chatModes 与保存决定同时恢复，不能根据当前设置猜测旧会话模式。
	chatModes map[string]string
	// chatCreated 用原保存决定定位会话，撤销保存后仍可按读权打开。
	chatCreated map[string]time.Time
	reads       map[string]string
	categories  map[string]string
	// 历史保存号和命令摘要只供词表目录核账，含后来撤销的保存。
	imeStores map[string]string
	// 最近的结果存储决定。已撤销的键对应空值，曾保存过不等于允许继续写。
	resultStores map[string]string
	// resultRefs 按每批最近保存决定定位选材。不可直接向页面交付。
	resultRefs []ResultRef
	// 包含已撤销的阅读决定，只校验曾获准的版本不能从清单消失。
	imeLatestRead uint64
	// 模拟记录只供重新固定原件并核对当前选项后辨认。不会授予传输能力。
	simulated map[string]Grant
	// 只认本进程的每份单次派发批准。与演示记录分开判断。
	transfers map[string]TransferPermit
	// responses 按派发号查临时范围，重启后只用于原尝试，不能获得派发权。
	responses map[string]responseScope
	// 本次列举已观察到时钟回拨时，必须重建清单，不能在同次决定中假定时间已经恢复。
	simulationTime bool
	// 所有词表导出决定只供应用复核，不在工作台列出路径、来源记录或命令。
	imeExports []IMEApproval
	// 仅由本次选样已核实的历史派生，不能跨修订保留。
	projectBlocks map[string]string
}

// ChatCreated 返回该会话初次签收保存决定的时间；不能据此排序轮次。
func (s Status) ChatCreated(id string) time.Time { return s.chatCreated[id] }

// ResultStore 返回最近的结果保存许可和是否曾决定保存。空许可不得写入后续决定。
// 已保存结果须另验阅读许可，历史决定也不能证明文件已落稳。
func (s Status) ResultStore(mode, record string) (string, bool) {
	grant, had := s.resultStores[mode+record]
	return grant, had
}

// RecordedIME 供核实历史保存依据，不能代替读取、保存或导出许可。
func (s Status) RecordedIME(grant string, c LocalCommand) bool {
	return c.Source == "ime" && c.Action == Store && s.imeStores[grant] != "" && s.imeStores[grant] == c.hash()
}

// HighestIMERead 返回曾获准阅读的最大词表版本号，仅用于检出清单回退，不表示当前可读。
func (s Status) HighestIMERead() uint64 { return s.imeLatestRead }

// ReadGrant 只为清单标注同次快照中生效的阅读许可。读取仍须通过 Acquire。
func (s Status) ReadGrant(source, collection, record string) string {
	return s.reads[source+"\x00"+collection+"\x00"+record]
}

// Status 只读当前权限，过期的接收和失效的阅读许可不进入可操作清单。
func (p *Policy) Status() (Status, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.StatusLocked()
}

// StatusLocked 仅供持本实例提交锁的执行者核对当前许可，不能以此代替实际使用时的判权。
// 查重时原暂存可能已失权，不能沿用预览时的状态，也不能再次申请同一把锁。
func (p *Policy) StatusLocked() (Status, error) {
	d, err := p.load()
	if err != nil {
		return Status{}, err
	}
	return p.status(d), nil
}

// 当前修订内重建有效决定。单次备份由签收任务展示和撤销，不列作可继续使用的权限。
func (p *Policy) status(d decisions) Status {
	result := Status{chatModes: make(map[string]string), chatCreated: make(map[string]time.Time), chatStores: make(map[string]string), Head: p.head(d), simulated: make(map[string]Grant), transfers: make(map[string]TransferPermit), reads: make(map[string]string), categories: make(map[string]string), imeStores: make(map[string]string), resultStores: make(map[string]string)}
	result.responses = make(map[string]responseScope)
	result.usedKeys = make(map[string]bool, len(d.Entries))
	resultOffset := map[string]int{}
	revoked := map[string]bool{}
	seen := map[string]bool{}
	now := p.now()
	result.simulationTime = p.observeSimulation(now)
	for _, e := range slices.Backward(d.Entries) {
		c := e.Command
		result.usedKeys[c.RequestKey] = true
		if c.Action == Classify {
			// 空值也是一次决定，不能退回到它之前的分类。
			id := c.Assignment.Conversation
			if _, seen := result.categories[id]; !seen {
				result.categories[id] = c.Assignment.Digest
			}
			continue
		}
		if c.Action == Backup {
			continue
		}
		if c.Action.ends() {
			revoked[c.Grant] = true
			continue
		}
		id := d.grantID(c.RequestKey)
		if c.Action == ArchiveOnly {
			if !revoked[id] {
				result.Restrictions = append(result.Restrictions, Restriction{ID: id, Rule: *c.Rule})
			}
			continue
		}
		if c.Action == Simulate || c.Action.dispatch() {
			// 同范围只认最近一次决定，撤销和过期都不能让旧决定复活。
			key := wordScope(c.Simulation.Template, c.Simulation.Recipient, c.Records)
			if c.Action == Simulate {
				if _, seen := result.simulated[key]; seen {
					continue
				}
				result.simulated[key] = Grant{}
				if !revoked[id] {
					result.simulated[key] = Grant{ID: id}
				}
			}
			// 是否允许取回本机暂存只看原许可、用途和时间，不能要求仍有外发权或沿用旧进程的发送许可。
			if c.Simulation.Stage && !revoked[ResponseGrant(id)] && result.simulationTime && !now.Before(e.Time) && now.Unix() < c.Simulation.Expires {
				step := wordStep
				if c.Source == "chat-model" {
					step = c.Collection
				}
				result.responses[id] = responseScope{job: OfflineJob(c.ExpectedIdentity, c.RequestKey), digest: key, expires: c.Simulation.Expires}
				result.Grants = append(result.Grants, Grant{ID: ResponseGrant(id), Action: Store, Source: "model-response", Collection: step, Count: 1, Time: e.Time, Expires: c.Simulation.Expires})
			}
			if revoked[id] {
				continue
			}
			// 退出后台即失去派发权。新进程不掌握旧签名依据，历史编号不进可用许可清单。
			if !result.simulationTime || now.Before(e.Time) || now.Unix() >= c.Simulation.Expires {
				continue
			}
			previous := Head{Identity: c.ExpectedIdentity, Revision: c.ExpectedRevision}
			if sum([]byte(p.sealPreview(previous, key, c.Simulation.Expires))) != c.Simulation.Ticket {
				continue
			}
			g := Grant{ID: id, Action: c.Action, Source: c.Source, Collection: c.Collection, Count: len(c.Records), Time: e.Time, Expires: c.Simulation.Expires}
			if c.Action == Simulate {
				result.simulated[key] = g
			} else {
				step := wordStep
				if c.Source == "chat-model" {
					step = c.Collection
				}
				result.transfers[id] = TransferPermit{action: c.Action, Approval: id, Retry: c.Retry, Job: OfflineJob(c.ExpectedIdentity, c.RequestKey), Step: step, Scope: key, Recipient: c.Simulation.Recipient, expires: c.Simulation.Expires}
			}
			result.Grants = append(result.Grants, g)
			continue
		}
		if c.Action == Export {
			result.imeExports = append(result.imeExports, IMEApproval{Grant: id, Key: c.RequestKey, Revision: c.ExpectedRevision + 1, Version: c.IMEVersion, Target: c.Export.Target, Time: e.Time, Revoked: revoked[id], hash: e.Hash})
			// 仅显示当前修订仍可发布的单次许可，之后的决定已经使它失效。
			if c.ExpectedRevision+1 != result.Head.Revision || p.activeExport != id {
				continue
			}
		}
		if c.Source == "chat" && c.Action == Store {
			// 逆序遍历到最早的记录，创建时间不能因重新授予保存而移动。
			result.chatCreated[c.Records[0]] = e.Time
			// 即使最新决定已撤销，也不能重新列出更早的保存许可。
			if _, seen := result.chatStores[c.Records[0]]; seen {
				continue
			}
			result.chatModes[c.Records[0]] = c.ChatMode
			result.chatStores[c.Records[0]] = ""
			if !revoked[id] {
				result.chatStores[c.Records[0]] = id
			}
		}
		if c.Source == "ime" && c.Action == Store {
			result.imeStores[id] = e.Hash
		}
		if c.Source == "ime-result" && c.Action == Store {
			key := c.Collection + c.Records[0]
			if _, seen := result.resultStores[key]; !seen {
				resultOffset[key] = len(result.resultRefs)
				result.resultRefs = append(result.resultRefs, ResultRef{Mode: c.Collection, Record: c.Records[0], Input: c.WordInput, Revision: c.ExpectedRevision + 1})
				if revoked[id] {
					result.resultStores[key] = ""
				} else {
					result.resultStores[key] = id
				}
			} else {
				// 逆序扫描。沿用最新许可中的输入，时间回到首次保存批准，不能用重授时间推断历史比较版。
				result.resultRefs[resultOffset[key]].Revision = c.ExpectedRevision + 1
				continue
			}
		}
		count := len(c.Records)
		if c.Action == Collect {
			count = 0
		}
		if c.Action == Read {
			if c.Source == "ime" {
				result.imeLatestRead = max(result.imeLatestRead, c.IMEVersion)
			}
			// 即使新许可已撤销，也不能重新展示旧许可覆盖同一版本。
			count = 0
			for _, record := range c.Records {
				key := c.Source + "\x00" + c.Collection + "\x00" + record
				if !seen[key] {
					seen[key] = true
					if !revoked[id] {
						result.reads[key] = id
					}
					count++
				}
			}
		}
		if revoked[id] || c.Action == Read && count == 0 || c.Action == Collect && !now.Before(p.collect[id].until) {
			continue
		}
		result.Grants = append(result.Grants, Grant{ID: id, Action: c.Action, Source: c.Source, Collection: c.Collection, Count: count, Time: e.Time, IMEVersion: c.IMEVersion})
	}
	slices.Reverse(result.imeExports)
	return result
}

// Selection 核对已消费的临时接收许可，返回内存选择的最晚保留时间，不能用于第二次接收。
func (p *Policy) Selection(id string) (time.Time, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	d, err := p.load()
	if err != nil {
		return time.Time{}, err
	}
	window := p.collect[id]
	if window.used && p.now().Before(window.until) && !d.revoked(id) {
		for _, e := range d.Entries {
			if e.Command.Action == Collect && d.grantID(e.Command.RequestKey) == id {
				return window.until, nil
			}
		}
	}
	return time.Time{}, ErrDenied
}

// liveSelection 只在短锁内核对本次预检。一个窗口只可产生一个永久保存决定。
func (p *Policy) liveSelection(d decisions, c LocalCommand) bool {
	window := p.collect[c.Intake]
	if !window.used || !p.now().Before(window.until) || d.revoked(c.Intake) {
		return false
	}
	for _, e := range slices.Backward(d.Entries) {
		past := e.Command
		if past.Intake == c.Intake {
			return false
		}
		if past.Action == Collect && d.grantID(past.RequestKey) == c.Intake {
			return past.Source == c.Source && past.Collection == c.Collection
		}
	}
	return false
}

// AcquireStore 在永久签收前一次核对完整选择和原决定。成功后须在本次提交结束时释放。
func (p *Policy) AcquireStore(ctx context.Context, grant string, c LocalCommand) (func(), error) {
	if c.Action != Store {
		return nil, ErrDenied
	}
	p.mu.Lock()
	if err := ctx.Err(); err != nil {
		p.mu.Unlock()
		return nil, err
	}
	d, err := p.load()
	if err != nil {
		p.mu.Unlock()
		return nil, err
	}
	// 词表保存可能依赖已读版本。本次决定之后修订再变化，须重新核对来源与选择。
	if (c.Source == "ime" || c.Source == "ime-result") && uint64(len(d.Entries)) != c.ExpectedRevision+1 {
		p.mu.Unlock()
		return nil, ErrDenied
	}
	window := p.collect[c.Intake]
	if c.Intake != "" && (!window.used || !p.now().Before(window.until) || d.revoked(c.Intake)) {
		p.mu.Unlock()
		return nil, ErrDenied
	}
	if c.Source == "chat" && (len(c.Records) != 1 || p.status(d).ChatStore(c.Records[0]) != grant) {
		p.mu.Unlock()
		return nil, ErrDenied
	}
	if d.signedStore(grant, c) && !d.revoked(grant) {
		return p.mu.Unlock, nil
	}
	p.mu.Unlock()
	return nil, ErrDenied
}

// EndSelection 释放已消费或已放弃的接收窗口，重交原决定不能再次接收。永久保存和阅读仍由独立决定控制。
func (p *Policy) EndSelection(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.collect, id)
}

// RecordedStore 仅供归档核对本次永久保存决定是否确实存在，包含后来已撤销的决定。
// 返回真不能用于接收、展示原文或执行写入。所有新操作必须通过 Acquire。
func (p *Policy) RecordedStore(ctx context.Context, want Access) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if want.Action != Store {
		return false, ErrDenied
	}
	d, err := p.load()
	if err != nil {
		return false, err
	}
	for _, e := range d.Entries {
		c := e.Command
		if c.Action == Store && c.Source == want.Source && c.Collection == want.Collection && d.grantID(c.RequestKey) == want.Grant {
			return slices.Contains(c.Records, want.Record), nil
		}
	}
	return false, nil
}

// SignedStore 仅核实原来是否按这个键、清单、顺序和范围签过保存决定。已撤销的记录仍可用于任务核账。
// 这项结果不能替代当前许可，实际保存始终重查 Acquire。
func (p *Policy) SignedStore(grant string, c LocalCommand) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	d, err := p.load()
	if err != nil {
		return false, err
	}
	return d.signedStore(grant, c), nil
}

func (d decisions) signedStore(grant string, c LocalCommand) bool {
	if c.Action != Store || c.ExpectedRevision >= uint64(len(d.Entries)) || d.grantID(c.RequestKey) != grant {
		return false
	}
	return d.Entries[c.ExpectedRevision].Hash == c.hash()
}

// ResultRef 只用于定位原有结果和选材依据。打开时仍须核对原件、用途及读权。
type ResultRef struct {
	// Mode 对应本地挑选、固定样本、离线任务或正式建议。
	Mode string
	// Record 绑定已保存的原结果。
	Record string
	// Input 绑定选材引用，不含正文。
	Input string
	// Revision 标记首次保存批准时刻，便于核对当时已有哪些版本。
	Revision uint64
}

// ResultRefs 返回每批一次的定位依据。无权读取的项只能用于提示范围不完整。
func (s Status) ResultRefs() []ResultRef { return slices.Clone(s.resultRefs) }

// HasDecision 只提示当前主体曾使用此键，不授予阅读、重交或保存许可。
func (s Status) HasDecision(key string) bool { return s.usedKeys[key] }
