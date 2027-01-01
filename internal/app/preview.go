package app

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/archive"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ErrDenied 说明目标或用途未获许可，不能靠重交旧决定扩大权限。
var ErrDenied = errors.New("没有此项本地权限")

// ErrExpired 表示临时接收或选择不再可用，需要用户决定是否重新接收。
var ErrExpired = errors.New("临时选择已失效，请重新预检")

// Decision 记录本机用户看到的策略状态及一次决定的去重键。
type Decision struct {
	// RequestKey 由同一次交互唯一生成，响应丢失时保持不变。
	RequestKey string `json:"requestKey"`
	// ExpectedIdentity 只允许使用用户做决定时取得的策略身份。
	ExpectedIdentity string `json:"expectedIdentity"`
	// ExpectedRevision 是确认时看到的授权修订。
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// RevokeCommand 只撤销指定许可，已保存文件不会因此被删除。
type RevokeCommand struct {
	// Decision 绑定本次撤销的时点与键。
	Decision
	// Grant 由后台授权清单给出。
	Grant string `json:"grant"`
	// Backup 仅从备份任务撤销时给出，限定许可所属签收号。
	Backup string `json:"backup,omitzero"`
}

// Option 是本次临时输入中可确认的一项，不包含正文和上游键。
type Option struct {
	// ID 由后台按本次记录计算，不能按标题选择。
	ID string `json:"id"`
	// Title 仅用于用户辨认。
	Title string `json:"title"`
	// Messages 是本项可保留的消息数。
	Messages int `json:"messages"`
	// Branch 只说明分叉时能否确定所选路径，不交出消息或节点编号。
	Branch string `json:"branch,omitzero"`
	// Snapshot 表示导出未提供会话键，只有精确匹配的快照可复用。
	Snapshot bool `json:"snapshot,omitzero"`
	// Known 表示在已完成的任务中找到了同一会话版本，不表示文件未被人工修改。
	Known bool `json:"known,omitzero"`
	// Bytes 是导出中此项参与签收的字节数，与页面选择一起累计。
	Bytes int `json:"bytes,omitzero"`
	// Created 是导出明确提供的会话时间。
	Created string `json:"created,omitzero"`
	// Project 仅展示可核实的来源项目名称。
	Project string `json:"project,omitzero"`
	// Location 为原文件内的序号，不含个人路径或文件名。
	Location string `json:"location,omitzero"`
}

// Preview 仅在获准接收后短期有效，不能作为永久保存回执。
type Preview struct {
	// ID 绑定本次临时许可，关服、过期或撤销都会失效。
	ID string `json:"id"`
	// Expires 是该批选择失效的 UTC 时间。
	Expires time.Time `json:"expires"`
	// Options 只含通过身份和证据核验的记录。
	Options []Option `json:"options"`
	// Duplicates 是本次输入内的原样副本数。
	Duplicates int `json:"duplicates"`
	// Invalid 是无法归档的记录数，与可选项分开。
	Invalid int `json:"invalid"`
	// Collection 为此次 ChatGPT 上传选择的本机集合号，内置样本不带编号。
	Collection int `json:"collection,omitzero"`
	// Limit 是本批可签收的原文总字节数，仅对文件导入展示。
	Limit int `json:"limit,omitzero"`
	// Isolated 是无法用于核对重复的既有任务数。
	Isolated int `json:"isolated,omitzero"`
	// Unrecognized 是无法确认属于会话的记录数。
	Unrecognized int `json:"unrecognized,omitzero"`
	// Unmatched 是资料或路径关系尚待核实的会话数。
	Unmatched int `json:"unmatched,omitzero"`
	// Ambiguous 统计同批内缺少会话键、内容又完全相同的所有记录，不作为可选项。
	Ambiguous int `json:"ambiguous,omitzero"`
	// Unsupported 是暂不支持附件等内容的会话数。
	Unsupported int `json:"unsupported,omitzero"`
	// Ignored 是未按 JSON 处理的文件数，不混入会话统计。
	Ignored int `json:"ignored,omitzero"`
}

// selection 持有临时输入，只在当前进程的受控窗口内可见。页面接收清单副本。
type selection struct {
	view  Preview
	input map[string]archive.Input
	timer *time.Timer
}

// ErrCapacity 表示授权容量已满。仍应允许查看和撤销现有许可。
var ErrCapacity = errors.New("授权记录已接近容量上限")

func permissionError(err error) error {
	switch {
	case err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, policy.ErrDenied):
		return ErrDenied
	case errors.Is(err, policy.ErrConflict):
		return ErrConflict
	case errors.Is(err, policy.ErrCapacity):
		return ErrCapacity
	default:
		return ErrStorage
	}
}

func (c Decision) command(action policy.Action) policy.LocalCommand {
	return policy.LocalCommand{RequestKey: c.RequestKey, ExpectedIdentity: c.ExpectedIdentity, ExpectedRevision: c.ExpectedRevision, Action: action}
}

// PermissionView 把后台可查回的导出清单与当前许可配对。许可本身不能证明文件已收到。
type PermissionView struct {
	// Status 为同一修订下的可撤销范围，不含原文。
	policy.Status
	// Previews 按许可倒序列出仍可查回的导出编号，使用时仍须复核。
	Previews []string `json:"previews,omitzero"`
}

// Permissions 取得当前权限和仍可查回的预检。签收、到期和撤销期间不展示半完成的清单。
func (a *App) Permissions() (PermissionView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.permissionsLocked()
}

// 由查询与交付复核共用。持 a.mu 才能让内存预检与许可清单对应。
func (a *App) permissionsLocked() (PermissionView, error) {
	s, err := a.policy.Status()
	if err != nil {
		return PermissionView{}, permissionError(err)
	}
	view := PermissionView{Status: s}
	for _, g := range s.Grants {
		if g.Action == policy.Collect && g.Source == "chatgpt" && a.previews[g.ID] != nil {
			view.Previews = append(view.Previews, g.ID)
		}
	}
	return view, nil
}

// Revoke 根据当初看到的状态撤销一个许可，重复提交不执行第二次。
func (a *App) Revoke(ctx context.Context, cmd RevokeCommand) (policy.Receipt, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return policy.Receipt{}, ErrStopped
	}
	if !commandKey.MatchString(cmd.RequestKey) || cmd.Grant == "" {
		return policy.Receipt{}, ErrInvalid
	}
	if cmd.Backup != "" {
		// 任务面板的撤销必须限定到这一份备份，迟到或串位的回执不能撤掉目录阅读。
		if len(cmd.Backup) != 65 || cmd.Backup[0] != 'B' || !digestID.MatchString(cmd.Backup[1:]) {
			return policy.Receipt{}, ErrInvalid
		}
		r, _, err := a.readBackup(cmd.Backup)
		if err != nil || r.Grant != cmd.Grant || r.Command.ExpectedIdentity != cmd.ExpectedIdentity {
			return policy.Receipt{}, ErrConflict
		}
	}
	c := cmd.command(policy.Revoke)
	c.Grant = cmd.Grant
	r, _, err := a.policy.Decide(ctx, c)
	if err == nil {
		a.dropPreview(cmd.Grant)
		a.notifyCleanup()
		if a.trial != nil {
			a.notifyWorker()
		}
	}
	return r, permissionError(err)
}

// 调用方持有 a.mu。撤销和停服立即清空待选正文，不等待定时器。
func (a *App) dropPreview(id string) {
	if a.inFlight.stopTransport != nil && a.inFlight.approval == id {
		a.inFlight.stopTransport()
	} else if a.inFlight.cancel != nil && a.inFlight.includes(id) {
		a.inFlight.cancel()
	}
	if a.upload.grant == id && a.upload.cancel != nil {
		a.upload.cancel()
	}
	if d := a.imeDraft; d != nil && (d.grant == id || d.prepare.Read == id) {
		a.dropIME()
	}
	if p := a.previews[id]; p != nil {
		p.timer.Stop()
		delete(a.previews, id)
		a.policy.EndSelection(id)
	}
}

// 仅依据后台解析的输入构造可选范围。坏记录单列，同批原样副本不再次进入选择。
func newSelection(id string, until time.Time, items []archive.Input) *selection {
	p := &selection{view: Preview{ID: id, Expires: until.UTC()}, input: make(map[string]archive.Input)}
	for _, in := range items {
		ref, err := archive.Identify(in)
		if err != nil {
			p.view.Invalid++
			continue
		}
		p.add(in, ref, 0)
	}
	return p
}

// add 仅用于刚核过身份的记录。内置材料不显示容量，传 0。
func (p *selection) add(in archive.Input, ref archive.Ref, size int) {
	key := ref.Scope()
	if _, ok := p.input[key]; ok {
		p.view.Duplicates++
		return
	}
	p.input[key] = in
	p.view.Options = append(p.view.Options, Option{ID: key, Title: in.Title, Messages: len(in.Messages), Bytes: size})
}

func (p *selection) copy() Preview {
	v := p.view
	v.Options = slices.Clone(v.Options)
	return v
}

// 内置材料各有明确的合成身份。8.1 原话没有时间，仅给有时间的排错记录提供时间示例。
func examples() ([]archive.Input, error) {
	var discussion Conversation
	if err := json.Unmarshal(demoFixture, &discussion, json.RejectUnknownMembers(true)); err != nil || !discussion.valid() {
		return nil, ErrInvalid
	}
	first := archive.Input{Source: "example", Collection: "sample", Key: "discussion", Location: "内置样本 · 1", Title: discussion.Title}
	prev := ""
	for i, m := range discussion.Messages {
		key := fmt.Sprintf("M%d", i+1)
		first.Messages = append(first.Messages, archive.Message{Key: key, Parent: prev, Position: i + 1, Role: m.Role, Text: m.Text})
		prev = key
	}
	quick := archive.Input{Source: "example", Collection: "sample", Key: "query", Location: "内置样本 · 2", Title: "短查询 · 换算时长", Messages: []archive.Message{
		{Key: "Q1", Position: 1, Role: "user", Text: "90 分钟是多少小时？"},
		{Key: "Q2", Parent: "Q1", Position: 2, Role: "assistant", Text: "1.5 小时。"},
	}}
	debug := archive.Input{Source: "example", Collection: "sample", Key: "diagnosis", Location: "内置样本 · 3", Title: "排错 · 本地预览端口被占用", Messages: []archive.Message{
		{Key: "D1", Position: 1, Role: "user", At: "2026-03-08T10:01:00+08:00", Text: "本地文档预览启动失败，提示 8080 端口已被占用。"},
		{Key: "D2", Parent: "D1", Position: 2, Role: "assistant", At: "2026-03-08T10:02:00+08:00", Text: "可以先确认是否已启动另一个预览实例，也可以选择其他空闲端口。"},
		{Key: "D3", Parent: "D2", Position: 3, Role: "user", At: "2026-03-08T10:04:00+08:00", Text: "确实有一个旧预览窗口。关闭旧窗口后在原端口重新启动，页面能打开了，没换端口。"},
	}}
	duplicate := first
	duplicate.Location = "内置样本 · 4"
	invalid := archive.Input{Source: "example", Collection: "sample", Title: "缺少消息的合成记录"}
	return []archive.Input{first, quick, debug, duplicate, invalid}, nil
}

// PreviewExamples 在一次性临时许可下读取合成样本，只在内存保留待选会话。
// 重交同一决定只能取原清单，不可跨重启或在过期后重新接收。
func (a *App) PreviewExamples(ctx context.Context, cmd Decision) (Preview, error) {
	if !commandKey.MatchString(cmd.RequestKey) {
		return Preview{}, ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return Preview{}, ErrStopped
	}
	if a.backup != "" {
		return Preview{}, ErrBackingUp
	}
	c := cmd.command(policy.Collect)
	c.Source, c.Collection = "example", "sample"
	r, fresh, err := a.policy.Decide(ctx, c)
	if err != nil {
		return Preview{}, permissionError(err)
	}
	if !fresh {
		p, err := a.selection(r.ID)
		if err != nil {
			return Preview{}, err
		}
		return p.copy(), nil
	}
	unlock, err := a.policy.Acquire(ctx, policy.Access{Action: policy.Collect, Grant: r.ID, Source: c.Source, Collection: c.Collection})
	if err != nil {
		return Preview{}, permissionError(err)
	}
	unlock()
	items, err := examples()
	if err != nil {
		return Preview{}, err
	}
	until, err := a.policy.Selection(r.ID)
	if err != nil {
		return Preview{}, permissionError(err)
	}
	p := newSelection(r.ID, until, items)
	a.keep(p)
	return p.copy(), nil
}

// keep 和 selection 由任务入口持锁调用。到期主动释放，同时在每次选取前核对，不能依赖定时器准时运行。
func (a *App) keep(p *selection) {
	id := p.view.ID
	p.timer = time.AfterFunc(time.Until(p.view.Expires), func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.dropPreview(id)
	})
	a.previews[id] = p
}

func (a *App) selection(id string) (*selection, error) {
	p := a.previews[id]
	if p == nil {
		return nil, ErrExpired
	}
	if _, err := a.policy.Selection(id); err != nil {
		if errors.Is(err, policy.ErrDenied) {
			a.dropPreview(id)
			return nil, ErrExpired
		}
		return nil, permissionError(err)
	}
	return p, nil
}
