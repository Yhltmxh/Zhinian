package policy

import (
	"context"
	"slices"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

// IMEReading 将涉及的已保存版本绑定到当次有效的阅读决定，重授后不能沿用旧许可。
type IMEReading struct {
	// Record 是已保存版本的正文记录摘要。
	Record string `json:"record"`
	// Read 是用户允许阅读这个版本的决定号。
	Read string `json:"read"`
}

// IMEExportScope 仅用于一次词表导出。应用另存完整命令，策略保留核账用的目标链和命令摘要。
// 签收或回执损坏时仍能识别已批准的旧目录，不必为此访问旧词条或旧目录。
type IMEExportScope struct {
	// Target 是本次核实的目标身份、位置及祖先摘要，不含路径。
	Target local.IMESite `json:"target"`
	// Request 绑定应用确认的输入、整对文件、目标、冲突决定和比较依据。
	Request string `json:"request"`
	// Read 限定 Records 中唯一一个输出版本的读权。
	Read string `json:"read"`
	// Last 只在本目标有上次发布时填写。
	Last IMEReading `json:"last,omitzero"`
	// Baseline 只在用户已核实所选部署基准时填写。
	Baseline IMEReading `json:"baseline,omitzero"`
}

func (c LocalCommand) validExport() bool {
	return c.Action == Export && c.Export != nil && c.Source == "ime" && c.Collection == "personal" && c.IMEVersion > 0 && len(c.Records) == 1 &&
		versionPattern.MatchString(c.Records[0]) && c.Export.Target.ID() != "" && versionPattern.MatchString(c.Export.Request) &&
		c.Export.Read != "" && c.Grant == "" && c.Backup == nil && c.Rule == nil && c.Assignment == nil && c.Intake == ""
}

// 新决定、装载历史和提交前共用相同检查。部分填写的口径不能按“没有基准”处理。
func (c LocalCommand) exportReadable(current func(string) string) bool {
	if !c.validExport() {
		return false
	}
	for _, want := range []IMEReading{{Record: c.Records[0], Read: c.Export.Read}, c.Export.Last, c.Export.Baseline} {
		if want != (IMEReading{}) && (!versionPattern.MatchString(want.Record) || want.Read == "" || current(want.Record) != want.Read) {
			return false
		}
	}
	return true
}

func (s Status) imeRead(record string) string { return s.ReadGrant("ime", "personal", record) }

// IMEApproval 仅供应用核对私有签收记录，历史存在不等于当前有权操作。
type IMEApproval struct {
	// Grant 是当次导出批准号。
	Grant string
	// Key 只用于查回原签收。
	Key string
	// Revision 是批准落稳时的策略修订，供按先后核对回执。
	Revision uint64
	// Version 是获准的输出版本。
	Version uint64
	// Target 用于核对所有旧目标，撤销也不能遗忘。
	Target local.IMESite
	// Time 是决定时间，仅供展示。
	Time time.Time
	// Revoked 表明用户已明确撤销这个决定。
	Revoked bool
	hash    string
}

// Matches 仅核账，不授予导出权。命令中的身份、修订和所有参数都须与原决定一致。
func (a IMEApproval) Matches(c LocalCommand) bool {
	return c.Action == Export && a.hash != "" && a.hash == c.hash()
}

// IMEExports 按决定顺序返回历史核账依据的副本，不能通过公开权限接口交付。
func (s Status) IMEExports() []IMEApproval {
	out := slices.Clone(s.imeExports)
	for i := range out {
		out[i].Target.Trail = slices.Clone(out[i].Target.Trail)
	}
	return out
}

// AcquireIMEExport 仅在签收或改名的短提交期间持有。禁止换目标、换输入或在另一项决定后重用。
func (p *Policy) AcquireIMEExport(ctx context.Context, grant string, c LocalCommand) (func(), error) {
	return p.acquireIME(ctx, grant, c, true)
}

// AcquireIMEReview 仅供事后核实本批发布结果或清理已证实的暂存。不能据此开工或改名。
// 不要求仍是最后一条决定，但所有原阅读许可和单次导出批准都必须未被撤销或替代。
func (p *Policy) AcquireIMEReview(ctx context.Context, grant string, c LocalCommand) (func(), error) {
	return p.acquireIME(ctx, grant, c, false)
}

func (p *Policy) acquireIME(ctx context.Context, grant string, c LocalCommand, execute bool) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p.mu.Lock()
	d, err := p.load()
	if err == nil {
		switch {
		case c.Action != Export || c.ExpectedRevision >= uint64(len(d.Entries)):
			err = ErrDenied
		case execute && (p.activeExport != grant || c.ExpectedRevision+1 != uint64(len(d.Entries))):
			err = ErrDenied
		case d.grantID(c.RequestKey) != grant || d.Entries[c.ExpectedRevision].Hash != c.hash() || d.revoked(grant) || !c.exportReadable(p.status(d).imeRead):
			err = ErrDenied
		default:
			err = ctx.Err()
		}
	}
	if err != nil {
		p.mu.Unlock()
		return nil, err
	}
	return p.mu.Unlock, nil
}

// BeginIMEExport 仅认领一次暂存。撤销或新决定会取消上下文，改名前须另取提交锁。
// 在最后一次短操作释放后再调用完成函数，关闭本次执行资格。
func (p *Policy) BeginIMEExport(ctx context.Context, grant string, c LocalCommand) (context.Context, func(), error) {
	unlock, err := p.AcquireIMEExport(ctx, grant, c)
	if err != nil {
		return nil, nil, err
	}
	defer unlock()
	if p.exportStarted {
		return nil, nil, ErrDenied
	}
	work, done, err := p.watch(ctx)
	if err != nil {
		return nil, nil, err
	}
	p.exportStarted = true
	return work, func() {
		p.EndIMEExport(grant)
		done()
	}, nil
}

// EndIMEExport 交还本次执行许可，也可在尚未开工便停止时调用。不会影响下一批。
func (p *Policy) EndIMEExport(grant string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.activeExport == grant {
		p.activeExport = ""
	}
}
