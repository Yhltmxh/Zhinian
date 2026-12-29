package app

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/archive"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ReadCommand 单独批准已归档的指定版本在本机展示，不授予外发或写入许可。
type ReadCommand struct {
	// Decision 包含用户同意时的修订、策略身份及此次决定键。
	Decision
	// Selected 是归档清单里的确切版本标识，不能为空。
	Selected []string `json:"selected"`
}

// ArchiveRow 是一条已完成的归档。没有读权时只返回任务中的非正文定位。
type ArchiveRow struct {
	// ID 绑定本机策略身份与选定版本，未授权清单不显示会话键或内容指纹。
	ID string `json:"id"`
	// JobID 可回到最初完成这次归档的任务。
	JobID string `json:"jobId"`
	// Number 是在签收清单中的位置，从 1 开始。
	Number int `json:"number"`
	// Submitted 是任务签收时间，不能当作对话时间。
	Submitted time.Time `json:"submitted"`
	// State 分为 locked、available 和 unavailable，分别表示未获读权、可读和记录待核。
	State string `json:"state"`
	// ReadGrant 供用户对照撤销当前阅读许可，不随未获授权的条目返回。
	ReadGrant string `json:"readGrant,omitzero"`
	// Title 只有核准读取后才返回。
	Title string `json:"title,omitzero"`
	// Messages 是获准展示的消息条数。
	Messages int `json:"messages,omitzero"`
	// Ref 只在获准阅读后返回，用于在同会话的不同版本之间切换。
	Ref *archive.Ref `json:"ref,omitzero"`
	// Relation 说明首份、追加或并列，不能据此判断新旧。
	Relation string `json:"relation,omitzero"`
	// ComparedTo 仅在比照版也可读时给出清单编号。
	ComparedTo string `json:"comparedTo,omitzero"`
}

// Catalog 按最近签收顺序列出原文版本，原样重导不重复展示。
type Catalog struct {
	// 只供传输层交付前复核，不能从客户端回传取得。
	head policy.Head
	// Rows 为受读权约束的列表。
	Rows []ArchiveRow `json:"rows"`
	// Isolated 是无法核实签收或进度的任务数，不能推断其中有几条会话。
	Isolated int `json:"isolated"`
}

type archiveEntry struct {
	// 任务签收时固定的资料库，用于筛去挂载不同的跳转。最终仍由归档核对实际发布回执。
	root   string
	head   policy.Head
	ref    archive.Ref
	row    ArchiveRow
	reused bool
}

// 归档列表和获准的阅读版共用一个选择号。不能把未授权的原文摘要直接交给页面。
func catalogID(namespace, scope string) string {
	return checksum([]byte("catalog\x00" + namespace + scope))
}

// archiveIndex 仅按已签收任务的完成事实定位，不能通过枚举磁盘或猜测版本得到新读权。
// 重导优先保留原任务引用。单个坏任务不影响其他会话。
func (a *App) archiveIndex(ctx context.Context) (map[string]archiveEntry, int, error) {
	head, err := a.policy.Head()
	if err != nil {
		return nil, 0, permissionError(err)
	}
	ids, err := a.data.SnapshotIDs("tasks")
	if err != nil {
		return nil, 0, ErrStorage
	}
	entries := make(map[string]archiveEntry)
	isolated := 0
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		r, _, err := a.load(id)
		if err != nil {
			isolated++
			continue
		}
		if r.Kind != "import" {
			continue
		}
		b, err := r.batch()
		if err != nil {
			isolated++
			continue
		}
		for i, item := range r.Items {
			if item.Outcome != "done" && item.Outcome != "reused" {
				continue
			}
			ref := b.Records[i].Ref
			// 原任务有可能晚于重导任务补记。编号必须独立于展示时选取的任务，
			// 也不能把临时输入指纹直接交给未获阅读许可的页面。
			key := catalogID(head.Identity, ref.Scope())
			reused := item.Outcome == "reused"
			if old, ok := entries[key]; ok {
				if !old.reused && reused || old.reused == reused && !r.Created.Before(old.row.Submitted) {
					continue
				}
			}
			row := ArchiveRow{ID: key, JobID: id, Number: i + 1, Submitted: r.Created, State: "locked"}
			entries[key] = archiveEntry{root: b.Root, head: head, ref: ref, row: row, reused: reused}
		}
	}
	return entries, isolated, nil
}

// Archives 以已签收的成功引用列清单，标题与消息数量必须经过当前按版本读权。
// 列表生成期间允许撤权，交付前核对修订，发生变化时丢弃整份旧结果。
func (a *App) Archives(ctx context.Context) (Catalog, error) {
	before, err := a.policy.Status()
	if err != nil {
		return Catalog{}, permissionError(err)
	}
	index, count, err := a.archiveIndex(ctx)
	if err != nil {
		return Catalog{}, err
	}
	result := Catalog{head: before.Head, Isolated: count}
	readable := make(map[archive.Ref]string)
	descriptions := make(map[string]archive.Description)
	for _, e := range index {
		row := e.row
		row.ReadGrant = before.ReadGrant(e.ref.Source, e.ref.Collection, e.ref.Scope())
		if row.ReadGrant == "" {
			result.Rows = append(result.Rows, row)
			continue
		}
		detail, err := a.archive.Describe(ctx, e.ref)
		switch {
		case err == nil:
			row.State, row.Title, row.Messages = "available", detail.Title, detail.Messages
			row.Ref, row.Relation = &e.ref, detail.Relation
			readable[e.ref], descriptions[row.ID] = row.ID, detail
		case ctx.Err() != nil:
			return Catalog{}, ctx.Err()
		case errors.Is(err, policy.ErrDenied):
			row.State, row.ReadGrant = "locked", ""
		case errors.Is(err, policy.ErrUnverified):
			return Catalog{}, ErrStorage
		default:
			row.State = "unavailable"
		}
		result.Rows = append(result.Rows, row)
	}
	// 仅在两份原文都可核实且有当前读权时，才把比照关系交给清单。
	for i, row := range result.Rows {
		if row.State == "available" {
			result.Rows[i].ComparedTo = descriptions[row.ID].ComparedID(readable)
		}
	}
	slices.SortFunc(result.Rows, func(x, y ArchiveRow) int {
		return cmp.Or(y.Submitted.Compare(x.Submitted), cmp.Compare(x.JobID, y.JobID), cmp.Compare(x.Number, y.Number))
	})
	after, err := a.policy.Head()
	if err != nil {
		return Catalog{}, permissionError(err)
	}
	if after != before.Head {
		return Catalog{}, ErrConflict
	}
	return result, nil
}

// AllowRead 只接收后台可核实的已归档选择，重复决定按原键核对。
func (a *App) AllowRead(ctx context.Context, c ReadCommand) (policy.Receipt, error) {
	if !commandKey.MatchString(c.RequestKey) || !digestID.MatchString(c.ExpectedIdentity) || len(c.Selected) == 0 || len(c.Selected) > 1000 {
		return policy.Receipt{}, ErrInvalid
	}
	index, _, err := a.archiveIndex(ctx)
	if err != nil {
		return policy.Receipt{}, err
	}
	cmd := c.command(policy.Read)
	for _, key := range c.Selected {
		e, ok := index[key]
		if !ok {
			return policy.Receipt{}, ErrInvalid
		}
		delete(index, key)
		cmd.Records = append(cmd.Records, e.ref.Scope())
		if cmd.Source == "" {
			cmd.Source, cmd.Collection = e.ref.Source, e.ref.Collection
		}
		if cmd.Source != e.ref.Source || cmd.Collection != e.ref.Collection {
			return policy.Receipt{}, ErrInvalid
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return policy.Receipt{}, ErrStopped
	}
	if a.backup != "" {
		return policy.Receipt{}, ErrBackingUp
	}
	receipt, _, err := a.policy.Decide(ctx, cmd)
	return receipt, permissionError(err)
}

// ArchiveDetail 把获准的原始证据与请求中的选择编号一并交回，供页面核对响应归属。
type ArchiveDetail struct {
	// 与定位到此版本时的权限快照绑定。
	head policy.Head
	// ID 对应本机清单的这一项，不能用显示标题替代。
	ID string `json:"id"`
	// Original 是核实当前阅读许可后取得的版本和消息。
	archive.Original
}

// Original 在交付时核实本机读权，返回当时保存的原话。
func (a *App) Original(ctx context.Context, id string) (ArchiveDetail, error) {
	if !digestID.MatchString(id) {
		return ArchiveDetail{}, ErrNotFound
	}
	index, _, err := a.archiveIndex(ctx)
	if err != nil {
		return ArchiveDetail{}, err
	}
	e, ok := index[id]
	if !ok {
		return ArchiveDetail{}, ErrNotFound
	}
	detail, err := a.archive.Read(ctx, e.ref)
	if err != nil {
		return ArchiveDetail{}, permissionError(err)
	}
	return ArchiveDetail{head: e.head, ID: id, Original: detail}, nil
}
