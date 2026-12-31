package app

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

const (
	imeTasks   = "ime-exports"
	imeIntents = "ime-intents"
	imeHolds   = "ime-holds"
	imeProofs  = "ime-receipts"
)

// 关联同一目标上一个有发布依据的版本及本次阅读决定，不能只凭版本号猜测文件。
type imeLink struct {
	// Version 是所引用任务的输出版本。
	Version uint64 `json:"version"`
	// Read 是预览时仍生效的版本阅读许可。
	Read string `json:"read"`
	// Proof 绑定具体成品回执，防止用另一目录中的同版替换。
	Proof string `json:"proof"`
}

func (l imeLink) ref() IMERef { return IMERef{Version: l.Version, Read: l.Read} }

// 整份订单由单次导出许可绑定。重启可核对其出处，无需打开已撤权的正文。
type imeOrder struct {
	// Command 保留原命令及当时用户确认的全部选择。
	Command IMEExportCommand `json:"command"`
	// Last 与命令所列的上次发布对应。
	Last imeLink `json:"last,omitzero"`
	// Baseline 与用户已核对的部署基准对应。
	Baseline imeLink `json:"baseline,omitzero"`
	// Dictionary 为该保存版的完整词典摘要。
	Dictionary string `json:"dictionary"`
	// Table 为同版短语表的摘要。
	Table string `json:"table"`
}

// 从清单和完整命令生成待批准范围。新签收另经策略批准，历史订单只能按原授权逐项核对。
func (o imeOrder) approval(b imeBook, target local.IMESite) (policy.LocalCommand, error) {
	q := o.Command
	if !q.valid() || !digestID.MatchString(q.Ticket) || !digestID.MatchString(o.Dictionary) || !digestID.MatchString(o.Table) ||
		q.Target != target.ID() || q.Revision > b.revision() {
		return policy.LocalCommand{}, ErrIsolated
	}
	raw, err := json.Marshal(o)
	if err != nil {
		return policy.LocalCommand{}, ErrIsolated
	}
	c := q.command(policy.Export)
	c.Source, c.Collection, c.IMEVersion = "ime", "personal", q.Output.Version
	c.Records = []string{b.index.Entries[q.Output.Version-1].Record}
	scope := &policy.IMEExportScope{Target: target, Request: checksum(raw), Read: q.Output.Read}
	bind := func(id string, l imeLink, dest *policy.IMEReading) bool {
		if id == "" {
			return l == (imeLink{})
		}
		if l.Version == 0 || l.Version > q.Revision || !grantName.MatchString(l.Read) || !digestID.MatchString(l.Proof) {
			return false
		}
		*dest = policy.IMEReading{Record: b.index.Entries[l.Version-1].Record, Read: l.Read}
		return true
	}
	if !bind(q.Last, o.Last, &scope.Last) || !bind(q.Baseline, o.Baseline, &scope.Baseline) {
		return policy.LocalCommand{}, ErrIsolated
	}
	c.Export = scope
	return c, nil
}

func (o imeOrder) matches(p local.IMEStamp) bool {
	return p.Valid() && p.Target == o.Command.Target && p.Operation == o.Command.id() && p.Dictionary.Digest == o.Dictionary && p.Table.Digest == o.Table
}

type imeRecord struct {
	// Schema 限定状态和回执格式。
	Schema int `json:"schema"`
	// Order 从首次签收到终态不变。
	Order imeOrder `json:"order"`
	// Grant 是本次导出决定号。
	Grant string `json:"grant"`
	// State 是任务进度，只有 publishing 允许凭已核实的成品补回执。
	State string `json:"state"`
	// Stop 只允许从未取消变为已请求取消。
	Stop bool `json:"stop,omitzero"`
	// Stamp 从两表暂存并验证成功后才有值，发布前持久化。
	Stamp local.IMEStamp `json:"stamp,omitzero"`
	// Reason 只记录可以向用户说明的停止原因。
	Reason string `json:"reason,omitzero"`
}

// 各区各写一次，快照校验绑定区域名。意图、暂停均不能充当成品回执。
type imeEvidence struct {
	// Schema 标识回执格式。
	Schema int `json:"schema"`
	// Grant 必须指向此任务的原导出决定。
	Grant string `json:"grant"`
	// Stamp 绑定本批目录和两份文件。尚未核得原件就暂停时为空。
	Stamp local.IMEStamp `json:"stamp"`
}

func (r imeRecord) evidence() imeEvidence {
	return imeEvidence{Schema: 1, Grant: r.Grant, Stamp: r.Stamp}
}

func (r imeRecord) proof() (string, error) {
	raw, err := json.Marshal(r.evidence())
	if err != nil {
		return "", ErrStorage
	}
	return checksum(raw), nil
}

// 正常进度按签收、写入、暂存、意图和完成占前五代。在途取消多一代，
// 已导出后发现外改只可再补一代，不能倒回可执行状态。
func (r imeRecord) valid(revision uint64) bool {
	if r.Schema != 1 || revision == 0 || revision > 6 {
		return false
	}
	has := r.Stamp != (local.IMEStamp{})
	if has && !r.Order.matches(r.Stamp) {
		return false
	}
	switch r.State {
	case "expired":
		return revision >= 2 && !r.Stop && (r.Reason == "interrupted" || r.Reason == "changed" || r.Reason == "withdrawn")
	case "cancelled":
		return revision >= 2 && r.Stop && r.Reason == ""
	case "review":
		return revision >= 2 && (r.Reason == "uncertain" || r.Reason == "changed" || r.Reason == "withdrawn")
	}
	if r.State == "exported" && r.Reason == "changed" {
		return revision == 6 && has && !r.Stop
	}
	if r.Reason != "" {
		return false
	}
	if r.Stop {
		if r.State != "writing" && r.State != "staged" {
			return false
		}
		revision--
	}
	switch r.State {
	case "queued":
		return revision == 1 && !has
	case "writing":
		return revision == 2 && !has
	case "staged":
		return revision == 3 && has
	case "publishing":
		return revision == 4 && has
	case "exported":
		return revision == 5 && has
	}
	return false
}

func (r imeRecord) pending() bool {
	switch r.State {
	case "queued", "writing", "staged", "publishing":
		return true
	}
	return false
}

type imeTask struct {
	approval policy.IMEApproval
	record   imeRecord
	revision uint64
	updated  time.Time
	// received 仅在独立回执与登记的发布意图相符时成立。
	received bool
	damaged  bool
}

func (t *imeTask) id() string { return imeJobID(t.approval.Key) }

func (t *imeTask) view(active string) IMEExportJob {
	p, r := t.approval, t.record
	j := IMEExportJob{ID: t.id(), Target: p.Target.ID(), Version: p.Version, State: r.State, Revision: t.revision, Reason: r.Reason, Created: p.Time, Updated: t.updated}
	switch {
	case t.damaged:
		j.State, j.Reason, j.Revision, j.Updated = "review", "record", 0, p.Time
	case r.State == "exported" && r.Reason == "changed":
		// 已确认的历史发布仍作上次回执，已变化的成品不再作为可用原件交付。
		j.State = "review"
	case r.pending() && active != j.ID:
		// 历史批准不能重新排队。仅恢复逻辑可按证据推进。
		j.State, j.Reason = "review", "uncertain"
	case r.pending():
		j.Stopping = r.Stop || p.Revoked
		if !j.Stopping && r.State != "publishing" {
			j.Grant = p.Grant
		}
	}
	return j
}

// 与两代快照一起核对完整字段，未知格式、缺项或额外字段均停在原记录。
func decodeIME(raw []byte, v any) bool {
	if json.Unmarshal(raw, v, json.RejectUnknownMembers(true)) != nil {
		return false
	}
	expected, err := json.Marshal(v)
	return err == nil && bytes.Equal(expected, raw)
}

// 证据和任务快照分别核对。单独还原轮换中的一代，不能抹去已登记的意图、回执或暂停。
func (a *App) imeEvidence(area string, t *imeTask) (present, valid bool) {
	s, err := a.data.ReadSnapshot(area, t.id())
	if errors.Is(err, os.ErrNotExist) {
		return false, true
	}
	var e imeEvidence
	return true, err == nil && s.Revision == 1 && decodeIME(s.Body, &e) && e == t.record.evidence()
}

func (a *App) writeIMEEvidence(area, id string, r imeRecord) error {
	a.imeProgress++
	raw, err := json.Marshal(r.evidence())
	if err != nil {
		return ErrStorage
	}
	s, err := a.data.SaveSnapshot(area, id, 0, raw)
	if err != nil || s.Revision != 1 {
		return ErrStorage
	}
	return nil
}

// 以策略中的签收键和目标为准。任务或回执损坏只冻结该目标，不采用损坏文件里的路径或状态。
func (a *App) readIMEExport(b imeBook, approval policy.IMEApproval) imeTask {
	t := imeTask{approval: approval, damaged: true}
	snap, err := a.data.ReadSnapshot(imeTasks, t.id())
	if err != nil || !decodeIME(snap.Body, &t.record) || !t.record.valid(snap.Revision) || t.record.Grant != approval.Grant {
		return t
	}
	r := t.record
	c, err := r.Order.approval(b, approval.Target)
	if err != nil || !approval.Matches(c) {
		return t
	}
	intent, ok := a.imeEvidence(imeIntents, &t)
	if !ok || (r.State != "review" && intent != (r.State == "publishing" || r.State == "exported")) {
		return t
	}
	held, ok := a.imeEvidence(imeHolds, &t)
	if !ok || held != (r.State == "review" || r.State == "exported" && r.Reason == "changed") {
		return t
	}
	received, ok := a.imeEvidence(imeProofs, &t)
	if !ok || received && (r.State != "publishing" && r.State != "exported") || !received && r.State == "exported" {
		return t
	}
	t.received = received
	t.updated, t.revision, t.damaged = snap.Updated, snap.Revision, false
	return t
}

type imeHistory []imeTask

func (h imeHistory) find(id string) *imeTask {
	for i := range h {
		if h[i].id() == id {
			return &h[i]
		}
	}
	return nil
}

// 调用方持有 a.mu。先按批准顺序列目标，再交叉核实实际签收和回执。
// 只有业务记录损坏时能按目标隔离。若批准历史自身缺项，无法证明任何新位置独立。
func (a *App) readIMELedger(ctx context.Context) (book imeBook, history imeHistory, resultErr error) {
	defer func() {
		// 无法核实完整历史时，恢复文件也不能直接沿用较早的确认。
		if resultErr != nil && ctx.Err() == nil {
			a.imeSecret = ""
		}
	}()
	b, err := a.imeBook(ctx)
	if err != nil {
		return imeBook{}, nil, err
	}
	approvals := b.status.IMEExports()
	ids := make(map[string]bool, len(approvals))
	for _, grant := range approvals {
		ids[imeJobID(grant.Key)] = true
	}
	for _, area := range []string{imeTasks, imeIntents, imeProofs, imeHolds} {
		names, err := a.data.SnapshotIDs(area)
		if err != nil {
			return imeBook{}, nil, ErrStorage
		}
		for _, id := range names {
			if !ids[id] {
				return imeBook{}, nil, ErrStorage
			}
		}
	}
	h := make(imeHistory, 0, len(approvals))
	for _, approval := range approvals {
		if err := ctx.Err(); err != nil {
			return imeBook{}, nil, err
		}
		task := a.readIMEExport(b, approval)
		if task.damaged && a.imeTargetID == approval.Target.ID() {
			a.imeSecret = ""
		}
		h = append(h, task)
	}
	return b, h, nil
}

// 仅导出核查与任务操作可补记已发现的暂停。消息查询只读 readIMELedger。
func (a *App) imeLedger(ctx context.Context) (imeBook, imeHistory, error) {
	b, h, err := a.readIMELedger(ctx)
	if err != nil || a.imeHold == "" {
		return b, h, err
	}
	task := h.find(a.imeHold)
	if task == nil || task.damaged || task.record.State != "exported" {
		return b, h, nil
	}
	if err := a.holdIMEReceipt(task); err != nil {
		return imeBook{}, nil, err
	}
	a.imeHold = ""
	return b, h, nil
}

type imePoint struct {
	space           local.IMESpace
	last            *imeTask
	firstVersion    uint64
	review, pending bool
}

func (p imePoint) latest() string {
	if p.last == nil {
		return ""
	}
	return p.last.id()
}

// 只有当前执行中的签收可以暂时排除自身。撤权、换目录或清空目录都不能排除其他历史。
func (h imeHistory) at(target, except string) imePoint {
	var point imePoint
	for i := range h {
		t := &h[i]
		if t.id() == except {
			continue
		}
		site := t.approval.Target
		point.space.History = append(point.space.History, site)
		if site.ID() != target {
			continue
		}
		if point.firstVersion == 0 {
			point.firstVersion = t.approval.Version
		}
		switch {
		case t.damaged || t.record.State == "review":
			point.review = true
		case t.record.pending():
			point.pending = true
		case t.record.State == "exported":
			point.last = t
			point.review = point.review || t.record.Reason == "changed"
			point.space.Outputs = append(point.space.Outputs, t.record.Stamp.IMEFolder)
		}
	}
	return point
}

// 只在已核实的一代上推进。关闭或同步失败也不猜测写入是否生效，交给重启核对。
func (a *App) saveIMETask(t *imeTask, next imeRecord) error {
	a.imeProgress++
	// 已经发布的任务只能补记一次原件变化，保留原回执和发布事实。
	held := t.record
	held.Reason = "changed"
	note := t.record.State == "exported" && next == held && t.received
	if !next.valid(t.revision+1) || next.Grant != t.approval.Grant || next.Order.Command.id() != t.id() ||
		(t.revision != 0 && (t.record.Order != next.Order || (!t.record.pending() && !note) || t.record.Stop && !next.Stop)) {
		return ErrIsolated
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return ErrStorage
	}
	var mark string
	switch {
	case next.State == "publishing":
		mark = imeIntents
	case next.State == "review" || note:
		mark = imeHolds
	}
	// 先记不可退回的边界，中间中断会被识别为状态不符，绝不自动清理或补发。
	if mark != "" {
		if err := a.writeIMEEvidence(mark, t.id(), next); err != nil {
			return err
		}
	}
	snap, err := a.data.SaveSnapshot(imeTasks, t.id(), t.revision, raw)
	if err != nil {
		return ErrStorage
	}
	t.record, t.updated, t.revision = next, snap.Updated, snap.Revision
	return nil
}

// 原件已经按改名意图核清。先记不可变回执再推进终态，回执已有时只补状态。
func (a *App) recordIMEPublication(t *imeTask) error {
	if t.damaged || t.record.State != "publishing" || !t.record.Order.matches(t.record.Stamp) {
		return ErrIsolated
	}
	if !t.received {
		if err := a.writeIMEEvidence(imeProofs, t.id(), t.record); err != nil {
			return err
		}
		t.received = true
	}
	r := t.record
	r.State = "exported"
	return a.saveIMETask(t, r)
}
