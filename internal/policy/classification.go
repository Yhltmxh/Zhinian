package policy

import "context"

// Classify 记录手动归属的切换与策略修订。归属正文和来源证据均由 archive 负责。
const Classify Action = "classify"

// Assignment 只引用一份本地分类，不用它识别原文版本或授予权限。
type Assignment struct {
	// Conversation 是带命名空间的稳定会话号。
	Conversation string `json:"conversation"`
	// Digest 是不可变分类的指纹，空串明确撤去两项手动归属。
	Digest string `json:"digest"`
}

func (c LocalCommand) validClassification() bool {
	if c.Action != Classify || c.Assignment == nil || c.Rule != nil || c.Backup != nil || c.Grant != "" || !KnownSource(c.Source, c.Collection) || len(c.Records) != 1 || !versionPattern.MatchString(c.Records[0]) {
		return false
	}
	a := c.Assignment
	return len(a.Conversation) == 65 && a.Conversation[0] == 'C' && versionPattern.MatchString(a.Conversation[1:]) && (a.Digest == "" || versionPattern.MatchString(a.Digest))
}

// CategoryDigest 仅供原文所有者在同一修订下查找应核对的分类，不表示有权查看。
func (s Status) CategoryDigest(conversation string) string { return s.categories[conversation] }

// BeginClassification 仅保护一次短暂的分类文件写入。必须按当前修订和读权核对。
// 已有同键决定时返回空释放函数，跳过写入并由 Decide 核对原参数及回执。
func (p *Policy) BeginClassification(ctx context.Context, c LocalCommand) (release func(), err error) {
	if c.Action != Classify || !c.valid() {
		return nil, ErrDenied
	}
	p.mu.Lock()
	defer func() {
		if release == nil {
			p.mu.Unlock()
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d, err := p.load()
	if err != nil {
		return nil, err
	}
	for _, e := range d.Entries {
		if e.Command.RequestKey == c.RequestKey {
			return nil, nil
		}
	}
	s := p.status(d)
	if s.Head.Identity != c.ExpectedIdentity || s.Head.Revision != c.ExpectedRevision {
		return nil, ErrConflict
	}
	if s.ReadGrant(c.Source, c.Collection, c.Records[0]) == "" {
		return nil, ErrDenied
	}
	return p.mu.Unlock, nil
}
