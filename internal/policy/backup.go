package policy

import (
	"context"
	"encoding/json/v2"
	"time"
)

// BackupScope 是一次手动备份的真实范围。由应用核实当前挂载后构造，不能从目录名推定。
type BackupScope struct {
	// Target 绑定目标位置和物理目录。
	Target string `json:"target"`
	// Vault 是已选主库的目录身份，未选时为空。
	Vault string `json:"vault,omitzero"`
	// Sources 是已选资料库的目录身份，未选时为空。
	Sources string `json:"sources,omitzero"`
	// Attachments 单独批准读取和复制所选库的支持附件，目录读权本身不包含附件字节。
	Attachments bool `json:"attachments"`
	// History 是对所选库的私有记录和本机任务、授权历史的独立选择，不扩大原文阅读范围。
	History bool `json:"history"`
}

func (s BackupScope) valid() bool {
	if s.Vault == "" && s.Sources == "" {
		return false
	}
	return versionPattern.MatchString(s.Target) && s.Vault != s.Sources && s.Vault != s.Target && s.Sources != s.Target &&
		(s.Vault == "" || versionPattern.MatchString(s.Vault)) && (s.Sources == "" || versionPattern.MatchString(s.Sources))
}

func (s BackupScope) readable(status Status) bool {
	return (s.Vault == "" || status.ReadGrant("markdown", "vault", s.Vault) != "") &&
		(s.Sources == "" || status.ReadGrant("markdown", "sources", s.Sources) != "")
}

// BackupPermit 绑定同一签收操作、一次批准和实际备份范围，不能替代执行前检查。
type BackupPermit struct {
	// Scope 必须与用户同意时完全一致。
	Scope BackupScope
	// Grant 是批准此操作时生成的许可 ID。
	Grant string
	// RequestKey 对应签收键，拒绝用相同范围执行另一单任务。
	RequestKey string
}

// MatchesIdentity 只判断私有回执上的编号是否属于该身份下的原请求，不能代替当前判权。
func (b BackupPermit) MatchesIdentity(identity string) bool {
	return versionPattern.MatchString(identity) && keyPattern.MatchString(b.RequestKey) &&
		(decisions{Namespace: identity}).grantID(b.RequestKey) == b.Grant
}

// 只认当前最后一条决定。即使范围完全相同，撤销重授也不能复用上一次批准。
func (p *Policy) checkBackup(ctx context.Context, permit BackupPermit) (decisions, error) {
	if err := ctx.Err(); err != nil {
		return decisions{}, err
	}
	d, err := p.load()
	if err != nil {
		return decisions{}, err
	}
	if len(d.Entries) == 0 {
		return decisions{}, ErrDenied
	}
	c := d.Entries[len(d.Entries)-1].Command
	if c.Action != Backup || c.RequestKey != permit.RequestKey || d.grantID(c.RequestKey) != permit.Grant ||
		*c.Backup != permit.Scope || !permit.Scope.readable(p.status(d)) {
		return decisions{}, ErrDenied
	}
	return d, ctx.Err()
}

// AcquireBackup 用于逐项核对和成品发布。返回的释放函数须在短操作后立即调用，慢复制在锁外。
func (p *Policy) AcquireBackup(ctx context.Context, permit BackupPermit) (func(), error) {
	p.mu.Lock()
	if _, err := p.checkBackup(ctx, permit); err != nil {
		p.mu.Unlock()
		return nil, err
	}
	return p.mu.Unlock, nil
}

// BeginBackup 登记在途复制，策略修订变化即取消。退出时先交还短锁，再调用释放函数。
func (p *Policy) BeginBackup(ctx context.Context, permit BackupPermit) (context.Context, func(), error) {
	unlock, err := p.AcquireBackup(ctx, permit)
	if err != nil {
		return nil, nil, err
	}
	defer unlock()
	return p.watch(ctx)
}

// 只导出决定证据，不能把副本直接装载为当前授权表。
type pastDecision struct {
	// ID 可与归档和任务中的历史决定相互核对。
	ID string `json:"id"`
	// Time 只标注发生时刻，顺序按数组下标确定。
	Time time.Time `json:"time"`
	// Action 记录当时批准的用途或撤销事件。
	Action Action `json:"action"`
	// Source 是来源类别，不含原文。
	Source string `json:"source,omitzero"`
	// Collection 只含本地集合或库类别。
	Collection string `json:"collection,omitzero"`
	// Records 保存纳入决定的指纹，不导出输入本身。
	Records []string `json:"records,omitzero"`
	// Assignment 是归属变更指纹，分类正文另按资料库和原文读权导出。
	Assignment *Assignment `json:"assignment,omitzero"`
	// Rule 是只归档决定的指纹范围，不含手动名称和原话。
	Rule *Rule `json:"rule,omitzero"`
	// Backup 仅对单次备份保留历史范围。
	Backup *BackupScope `json:"backup,omitzero"`
	// Intake 仅对应已经消费的采集决定。
	Intake string `json:"intake,omitzero"`
	// Grant 仅在撤销时指向原决定。
	Grant string `json:"grant,omitzero"`
}

// BackupHistory 按决定顺序提供历史证据，排除请求键、内存接收窗口、策略命名空间、可执行授权、会话与词表决定。
func (p *Policy) BackupHistory(ctx context.Context, permit BackupPermit) ([]byte, error) {
	if !permit.Scope.History {
		return nil, ErrDenied
	}
	p.mu.Lock()
	d, err := p.checkBackup(ctx, permit)
	p.mu.Unlock()
	if err != nil {
		return nil, err
	}
	excluded := make(map[string]bool)
	history := make([]pastDecision, 0, len(d.Entries))
	for _, e := range d.Entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c := e.Command
		// 撤销只有原决定号。按时间顺序一并剔除引用，避免旧备份泄露会话、词表许可。
		if c.Source == "chat" || c.Source == "ime" || c.Source == "ime-note" || c.Source == "ime-result" || c.Action == Simulate || c.Action == Offline || excluded[c.Grant] {
			excluded[d.grantID(c.RequestKey)] = true
			if c.Simulation != nil && c.Simulation.Stage {
				excluded[ResponseGrant(d.grantID(c.RequestKey))] = true
			}
			continue
		}
		history = append(history, pastDecision{ID: d.grantID(c.RequestKey), Time: e.Time, Action: c.Action, Source: c.Source, Collection: c.Collection, Records: c.Records, Assignment: c.Assignment, Rule: c.Rule, Backup: c.Backup, Intake: c.Intake, Grant: c.Grant})
	}
	return json.Marshal(history)
}

// CheckBackup 在一项慢读取或复制前核实实际范围，返回时不持锁。不能代替发布用的 AcquireBackup。
func (p *Policy) CheckBackup(ctx context.Context, permit BackupPermit) error {
	unlock, err := p.AcquireBackup(ctx, permit)
	if err != nil {
		return err
	}
	unlock()
	return nil
}
