package app

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/ime"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 版本清单不含词条正文。用同一个快照切换当前修订并记下回执，读清单不打开旧版。
type imeIndex struct {
	// Schema 限定目录格式，未知时不得当成空表覆盖。
	Schema int `json:"schema"`
	// Entries 按版本号升序追加，长度等于当前修订。
	Entries []imeEntry `json:"entries"`
}

type imeEntry struct {
	// Command 为同键查回保留确认的每一个参数。
	Command IMESave `json:"command"`
	// Store 是单独的保存许可，决定正文记录名。
	Store string `json:"store"`
	// Record 绑定不可变整版及其格式，不返回给工作台。
	Record string `json:"record"`
	// Adopted 与当前修订和保存回执同时生效，不含正文。旧手填版本无此项。
	Adopted []imeAdoption `json:"adopted,omitzero"`
	// Linked 标明本版有来源，继续编辑同一行时也需显示期间复核。
	Linked bool `json:"linked,omitzero"`
	// Derived 仅登记本版新增的受限行号。重建时无需读取失权版即可拒绝摘除出处。
	Derived []string `json:"derived,omitzero"`
	// Saved 为本次保存的 UTC 时间。
	Saved time.Time `json:"saved"`
}

type imeFile struct {
	// Schema 共同指定行结构、拼写和生成格式。
	Schema int `json:"schema"`
	// Version 是词典头使用的版本号。
	Version uint64 `json:"version"`
	// Command 把本批和冲突决定绑定到不可变正文，防止借用其他回执。
	Command IMESave `json:"command"`
	// Rows 保留完整行序和选用状态。
	Rows []ime.Row `json:"rows"`
	// Origins 记录这版所有建议行，包括派生副本、已编辑行和排除项。
	Origins []imeOrigin `json:"origins,omitzero"`
}

type imeBook struct {
	// proof 只供一次调用共用。凡打开正文或加入建议均须关闭。
	proof  *imeProof
	index  imeIndex
	status policy.Status
	// indexRevision 为 0 仅表示尚未创建目录，首版保存前先建立独立的空清单。
	indexRevision uint64
	// markRevision 每次提交清单后独立推进，能检出两代一起回退的情况。
	markRevision uint64
}

func (s IMESave) approval(version uint64, record string) policy.LocalCommand {
	c := s.command(policy.Store)
	c.Source, c.Collection, c.Intake, c.IMEVersion = "ime", "personal", s.Grant, version
	c.Records = []string{record}
	return c
}

// 清单可能在提交后、独立标记推进前领先一代。将非正文索引也绑定到已记录的保存决定，
// 防止只还原部分清单而恢复已采用建议，或在重建时丢失受限行号。旧手填记录沿用原命令。
func (e imeEntry) approval(n uint64) policy.LocalCommand {
	c := e.Command.approval(n, e.Record)
	if e.Command.Edit.ID != "" || e.Linked || len(e.Adopted) > 0 || len(e.Derived) > 0 {
		// 仅待办附加整份确认。旧手填和已采用版沿用原摘要字节。
		var confirmed *IMESave
		if e.Command.Edit.ID != "" {
			confirmed = &e.Command
		}
		raw, err := json.Marshal(struct {
			Adopted   []imeAdoption
			Derived   []string
			Linked    bool
			Confirmed *IMESave `json:"confirmed,omitzero"`
		}{e.Adopted, e.Derived, e.Linked, confirmed})
		if err != nil {
			return policy.LocalCommand{}
		}
		c.IMEOrigins = checksum(raw)
	}
	return c
}

// 每个新增受限行号只记一次。查阅此索引不授予打开对应词条的权利。
func (b imeBook) protectedIDs() map[string]bool {
	ids := make(map[string]bool)
	for _, e := range b.index.Entries {
		for _, id := range e.Derived {
			ids[id] = true
		}
	}
	return ids
}

func (s IMESave) valid() bool {
	work := s.Edit == (EditRef{}) && s.Check == "" || s.Edit.valid() && digestID.MatchString(s.Check) && !s.Rebuild
	return work && commandKey.MatchString(s.RequestKey) && digestID.MatchString(s.ExpectedIdentity) && grantName.MatchString(s.Grant)
}

// 与权限记录交叉核账，不从可读版本中猜测当前修订。独立标记使整个词表目录丢失也会停写。
func (a *App) imeBook(ctx context.Context) (book imeBook, resultErr error) {
	defer func() {
		if errors.Is(resultErr, ErrStorage) {
			a.imeSecret = ""
		}
	}()
	if a.stopped {
		return imeBook{}, ErrStopped
	}
	if err := ctx.Err(); err != nil {
		return imeBook{}, err
	}
	status, err := a.policy.Status()
	if err != nil {
		return imeBook{}, permissionError(err)
	}
	b := imeBook{proof: newIMEProof(), status: status, index: imeIndex{Schema: 1}}
	// 按修订只新增独立标记，不在固定两个文件内轮换。把一版旧文件放回原位
	// 无法抹去后续版本的标记。只查名称和最后一份摘要，无需打开各版词条。
	marks, err := a.data.SnapshotIDsWithPrefix("identity", "ime-v-")
	if err != nil {
		return imeBook{}, ErrStorage
	}
	for i, id := range marks {
		if id != imeMarkID(uint64(i+1)) {
			return imeBook{}, ErrStorage
		}
	}
	b.markRevision = uint64(len(marks))
	snap, err := a.data.ReadSnapshot("ime", "catalog")
	if errors.Is(err, os.ErrNotExist) && b.markRevision == 0 && status.HighestIMERead() == 0 {
		ids, err := a.data.SnapshotIDs("ime")
		if err != nil || len(ids) != 0 {
			return imeBook{}, ErrStorage
		}
		return b, nil
	}
	var index imeIndex
	if err != nil || json.Unmarshal(snap.Body, &index, json.RejectUnknownMembers(true)) != nil || index.Schema != 1 || index.Entries == nil || snap.Revision != uint64(len(index.Entries))+1 ||
		status.HighestIMERead() >= snap.Revision || b.markRevision > snap.Revision || snap.Revision-b.markRevision > 1 || b.markRevision == 0 && snap.Revision != 1 {
		return imeBook{}, ErrStorage
	}
	// 清单与回执原子切换后、推进标记前可能中断。只接受刚好领先一代且旧前缀
	// 与独立标记逐字节吻合的清单。只读操作不补写，下一次获准保存先补齐标记。
	if b.markRevision > 0 {
		mark, err := a.data.ReadSnapshot("identity", imeMarkID(b.markRevision))
		if err != nil || mark.Revision != 1 {
			return imeBook{}, ErrStorage
		}
		expected, err := imeMark(status.Head.Identity, imeIndex{Schema: 1, Entries: index.Entries[:b.markRevision-1]})
		if err != nil || !bytes.Equal(expected, mark.Body) {
			return imeBook{}, ErrStorage
		}
	}
	var prior uint64
	for i, e := range index.Entries {
		if err := ctx.Err(); err != nil {
			return imeBook{}, err
		}
		c := e.Command
		if !c.valid() || i == 0 && c.Rebuild || c.ExpectedIdentity != status.Head.Identity || c.ExpectedRevision <= prior || e.Saved.IsZero() ||
			!status.RecordedIME(e.Store, e.approval(uint64(i+1))) {
			return imeBook{}, ErrStorage
		}
		prior = c.ExpectedRevision
	}
	b.index, b.indexRevision = index, snap.Revision
	return b, nil
}

func (b imeBook) revision() uint64 { return uint64(len(b.index.Entries)) }

func (b imeBook) entry(n uint64) (imeEntry, error) {
	if n == 0 || n > b.revision() {
		return imeEntry{}, ErrInvalid
	}
	return b.index.Entries[n-1], nil
}

func (b imeBook) ref(n uint64) IMERef {
	e, err := b.entry(n)
	if err != nil {
		return IMERef{}
	}
	return IMERef{Version: n, Read: b.status.ReadGrant("ime", "personal", e.Record)}
}

func (b imeBook) readable(q IMERef) bool {
	return q.Read != "" && q == b.ref(q.Version)
}

// 必须先取得本版读权，才打开对应的正文快照。失权时不读取、不做摘要也不尝试较早一代。
func (a *App) openIME(ctx context.Context, b imeBook, q IMERef) (opened IMEOpened, resultErr error) {
	// 核验曾失败时，即使同版原件重新出现也须重新确认。
	defer func() {
		if errors.Is(resultErr, ErrStorage) {
			a.imeSecret = ""
		}
	}()
	if !b.readable(q) {
		return IMEOpened{}, ErrDenied
	}
	e := b.index.Entries[q.Version-1] // readable 已按当前清单核实编号和读权。
	release, err := a.policy.Acquire(ctx, policy.Access{Action: policy.Read, Source: "ime", Collection: "personal", Record: e.Record, Grant: q.Read})
	if err != nil {
		return IMEOpened{}, permissionError(err)
	}
	snap, err := a.data.ReadSnapshot("ime", "version-"+e.Store)
	release()
	if err != nil || snap.Revision != 1 || checksum(snap.Body) != e.Record {
		return IMEOpened{}, ErrStorage
	}
	var f imeFile
	if json.Unmarshal(snap.Body, &f, json.RejectUnknownMembers(true)) != nil || f.Schema != 1 || f.Version != q.Version || f.Command != e.Command || f.Rows == nil || e.Linked != (len(f.Origins) > 0) {
		return IMEOpened{}, ErrStorage
	}
	raw, err := json.Marshal(f)
	if err != nil || !bytes.Equal(raw, snap.Body) {
		return IMEOpened{}, ErrStorage
	}
	p := ime.Preview(f.Version, f.Rows)
	if len(p.Errors) > 0 || p.NeedsKeep() != f.Command.Keep {
		return IMEOpened{}, ErrStorage
	}
	if err := ctx.Err(); err != nil {
		return IMEOpened{}, err
	}
	traces, _, err := a.traceRows(ctx, b, f.Rows, f.Origins, f.Version)
	if err != nil {
		return IMEOpened{}, err
	}
	return IMEOpened{IMERef: q, Traces: traces, origins: f.Origins, Head: b.status.Head, Revision: b.revision(), Rows: f.Rows, Result: p}, nil
}

func imeMarkID(revision uint64) string { return fmt.Sprintf("ime-v-%020d", revision) }

func imeMark(identity string, index imeIndex) ([]byte, error) {
	raw, err := json.Marshal(index)
	if err != nil {
		return nil, ErrStorage
	}
	return json.Marshal(identity + "-" + checksum(raw))
}

// 标记本身只存策略身份与已确认清单的摘要，回退和同代换入都不能再沿用。
func (a *App) markIME(b imeBook) error {
	marker, err := imeMark(b.status.Head.Identity, b.index)
	if err != nil {
		return ErrStorage
	}
	if _, err := a.data.SaveSnapshot("identity", imeMarkID(b.markRevision+1), 0, marker); err != nil {
		return ErrStorage
	}
	return nil
}

// 调用者持有保存许可的提交锁。先写新版本，再一次推进清单。中断后未被清单引用的
// 快照不会供读取、覆盖或复用，原清单不回退。提交报错时只能按原命令核对。
func (a *App) publishIME(ctx context.Context, b imeBook, e imeEntry, body []byte, until time.Time) error {
	if b.indexRevision == 0 {
		raw, err := json.Marshal(b.index)
		if err != nil {
			return ErrStorage
		}
		if _, err := a.data.SaveSnapshot("ime", "catalog", 0, raw); err != nil {
			return ErrStorage
		}
		b.indexRevision = 1
	}
	if b.markRevision != b.indexRevision {
		if err := a.markIME(b); err != nil {
			return err
		}
		b.markRevision = b.indexRevision
	}
	b.index.Entries = append(b.index.Entries, e)
	raw, err := json.Marshal(b.index)
	if err != nil {
		return ErrStorage
	}
	if len(raw) > local.SnapshotLimit {
		return ErrCapacity
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !time.Now().Before(until) {
		return ErrExpired
	}
	if _, err := a.data.SaveSnapshot("ime", "version-"+e.Store, 0, body); err != nil {
		return ErrStorage
	}
	// 持锁期间撤权不能越过提交，但文件同步可能跨过会话或接收截止时刻。
	if err := ctx.Err(); err != nil {
		return err
	}
	if !time.Now().Before(until) {
		return ErrExpired
	}
	// 本体落稳并未采用。切换可见清单前再次核对原件，失败时保留未引用的本体。
	if !b.proof.valid() {
		return ErrConflict
	}
	if _, err := a.data.SaveSnapshot("ime", "catalog", b.indexRevision, raw); err != nil {
		return ErrStorage
	}
	return a.markIME(b)
}
