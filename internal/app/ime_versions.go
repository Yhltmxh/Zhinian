package app

import (
	"context"
	"encoding/json/v2"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/ime"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// IMEPrepare 在接收本批前固定编辑起点。保存已有词表时要核实对应版读权。
type IMEPrepare struct {
	// Decision 只授权临时接收。
	Decision
	// Base 是开始编辑时看到的当前修订，首次为 0。
	Base uint64 `json:"base"`
	// RebuildFrom 只在明确从早于 Base 的可读版本另起草稿时给出。
	RebuildFrom uint64 `json:"rebuildFrom,omitzero"`
	// RebuildEmpty 必须主动选空表，不能由缺失的版本号或读权推断。
	RebuildEmpty bool `json:"rebuildEmpty,omitzero"`
	// Read 是实际编辑来源的读权，首次新建或明确选空表时不带。
	Read string `json:"read,omitzero"`
}

// IMESave 只引用已核实的内存预览，不能附带另一组正文。
type IMESave struct {
	// Edit 仅在明确确认本机待办时绑定原命令修订，随同版本清单原子提交。
	Edit EditRef `json:"edit,omitzero"`
	// Check 固定确认当时的对象、整行变化和选用行差异。
	Check string `json:"check,omitzero"`
	// Decision 是本次独立的永久保存决定。
	Decision
	// Grant 为原单次接收许可。
	Grant string `json:"grant"`
	// Rebuild 重新确认以所选旧版或空表另存，后续导出须另选空目标。
	Rebuild bool `json:"rebuild,omitzero"`
	// Keep 仅在核对后保留短码冲突时为真。
	Keep bool `json:"keep"`
}

// IMESaved 是版本发布后的保存回执，不授予阅读或导出。
type IMESaved struct {
	// Version 是本次另存的新版本号。
	Version uint64 `json:"version"`
	// Grant 为本次保存许可编号。
	Grant string `json:"grant"`
}

// IMERead 只申请读取明确的一版。
type IMERead struct {
	// Decision 与本次授权修订和命令键绑定。
	Decision
	// Version 为已经保存的版本号。
	Version uint64 `json:"version"`
}

// IMERef 固定要读取的版本和用户已核实的读权。重新授权不能复用它。
type IMERef struct {
	// Version 指向不可变的词表版本。
	Version uint64 `json:"version"`
	// Read 是当前读权编号。
	Read string `json:"read"`
}

// IMEVersion 为清单标注保存时间、重建状态和可用读权。
type IMEVersion struct {
	// IMERef 的 Read 为空时仍可展示本版编号。
	IMERef
	// Rebuilt 标明本次保存从旧版或空表重建，没有继承后续修订。
	Rebuilt bool `json:"rebuilt,omitzero"`
	// Linked 表示已获读权的版本带有笔记出处，显示中须继续核对来源。
	Linked bool `json:"linked,omitzero"`
	// Saved 为本机保存时刻，UTC。
	Saved time.Time `json:"saved"`
}

// IMEHistory 无需打开各版正文，不提供内容摘要。
type IMEHistory struct {
	// Head 是当前权限修订。
	Head policy.Head `json:"head"`
	// Revision 是最近一次保存的版本号。
	Revision uint64 `json:"revision"`
	// Versions 按版本号从新到旧列出，包括未授权阅读的版本。
	Versions []IMEVersion `json:"versions"`
}

// IMEOpened 为一次获准的整版读取，交付前仍须复核。
type IMEOpened struct {
	// IMERef 标记本次读取对应的版本及许可。
	IMERef
	// Head 是读取时的策略修订。
	Head policy.Head `json:"head"`
	// Revision 是另起编辑时需要核对的当前修订。
	Revision uint64 `json:"revision"`
	// Rows 含用户当时排除的行，保持原顺序和编号。
	Rows []ime.Row `json:"rows"`
	// Traces 只含经原件与结果复核的建议出处，行号与 Rows 对应。
	Traces []IMETrace `json:"traces,omitzero"`
	// 未经页面转交的私有出处，继续编辑时原样继承。
	origins []imeOrigin
	// Result 从已核实的不可变版本重新生成。
	ime.Result
}

// 只根据已提交的清单查回，不打开正文或重做原命令。
func (a *App) savedIME(b imeBook, cmd IMESave) (IMESaved, error) {
	for i, e := range b.index.Entries {
		if e.Command.RequestKey != cmd.RequestKey {
			continue
		}
		if cmd.Edit.ID != "" && a.chatSession(b.status, cmd.Edit.Session).Read == "" {
			return IMESaved{}, ErrDenied
		}
		if e.Command != cmd {
			return IMESaved{}, ErrConflict
		}
		return IMESaved{Version: uint64(i + 1), Grant: e.Store}, nil
	}
	return IMESaved{}, nil
}

// SaveIME 只在原修订上另存本次选项。重交同一命令仅返回原回执，不能借重交获得正文。
func (a *App) SaveIME(ctx context.Context, cmd IMESave) (IMESaved, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.saveIME(ctx, cmd)
}

func (a *App) saveIME(ctx context.Context, cmd IMESave) (IMESaved, error) {
	if !cmd.valid() {
		return IMESaved{}, ErrInvalid
	}
	if cmd.Edit.ID != "" {
		if err := a.canChat(); err != nil {
			return IMESaved{}, err
		}
	}
	b, err := a.imeBook(ctx)
	if err != nil {
		return IMESaved{}, err
	}
	if r, err := a.savedIME(b, cmd); r.Version != 0 || err != nil {
		return r, err
	}
	if a.backup != "" {
		return IMESaved{}, ErrBackingUp
	}
	draft := a.imeDraft
	if draft == nil || cmd.Grant != draft.grant || draft.rows == nil {
		return IMESaved{}, ErrExpired
	}
	if draft.edit != cmd.Edit || draft.check != cmd.Check || draft.head != b.status.Head || draft.head.Identity != cmd.ExpectedIdentity || draft.head.Revision != cmd.ExpectedRevision || draft.prepare.Base != b.revision() {
		return IMESaved{}, ErrConflict
	}
	defer b.proof.close()
	if err := a.confirmSave(ctx, b, draft, cmd.RequestKey); err != nil {
		// 核对笔记时曾让出任务锁。另一页可能已提交相同命令，此处只按原键查回。
		if b.proof.stale {
			current, check := a.imeBook(ctx)
			if check != nil {
				return IMESaved{}, check
			}
			if r, check := a.savedIME(current, cmd); r.Version != 0 || check != nil {
				return r, check
			}
		}
		return IMESaved{}, err
	}
	n := b.revision() + 1
	result := ime.Preview(n, draft.rows)
	if len(result.Errors) != 0 || suggestionConflict(draft.rows, draft.origins, result) || cmd.Keep != result.NeedsKeep() || cmd.Rebuild != (draft.prepare.RebuildEmpty || draft.prepare.RebuildFrom != 0) {
		return IMESaved{}, ErrInvalid
	}
	raw, err := json.Marshal(imeFile{Schema: 1, Version: n, Command: cmd, Rows: draft.rows, Origins: draft.origins})
	if err != nil {
		return IMESaved{}, ErrInvalid
	}
	e := imeEntry{Command: cmd, Adopted: draft.adopted, Linked: len(draft.origins) > 0, Record: checksum(raw), Saved: time.Now().UTC()}
	known := b.protectedIDs()
	for _, o := range draft.origins {
		if !known[o.Row] {
			e.Derived = append(e.Derived, o.Row)
		}
	}
	c := e.approval(n)
	receipt, _, err := a.policy.Decide(ctx, c)
	if err != nil {
		return IMESaved{}, permissionError(err)
	}
	// 即使持久化失败，也不能用本次临时选择发起另一份保存。
	defer a.dropIME()
	release, err := a.policy.AcquireStore(ctx, receipt.ID, c)
	if err != nil {
		return IMESaved{}, permissionError(err)
	}
	defer release()
	// 等待保存锁期间来源可能已变，写第一份正文前先复核，切换清单前还要再核一次。
	if !b.proof.valid() {
		return IMESaved{}, ErrConflict
	}
	e.Store = receipt.ID
	if err := a.publishIME(ctx, b, e, raw, draft.until); err != nil {
		return IMESaved{}, err
	}
	return IMESaved{Version: n, Grant: e.Store}, nil
}

// ListIME 只查询版本清单和可用读权。在交付前须再调用 ConfirmDelivery。
func (a *App) ListIME(ctx context.Context) (IMEHistory, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	b, err := a.imeBook(ctx)
	if err != nil {
		return IMEHistory{}, err
	}
	return b.history(), nil
}

// 交付时按同一清单重建标记，不能让调用者更换版本读权或去掉来源提示。
func (b imeBook) history() IMEHistory {
	h := IMEHistory{Head: b.status.Head, Revision: b.revision()}
	for i := b.revision(); i > 0; i-- {
		ref, entry := b.ref(i), b.index.Entries[i-1]
		h.Versions = append(h.Versions, IMEVersion{IMERef: ref, Linked: ref.Read != "" && entry.Linked, Saved: entry.Saved, Rebuilt: entry.Command.Rebuild})
	}
	return h
}

// AllowIMERead 独立授权读取整个版本，含排除行。授权本身不打开正文。
func (a *App) AllowIMERead(ctx context.Context, cmd IMERead) (policy.Receipt, error) {
	if !commandKey.MatchString(cmd.RequestKey) || !digestID.MatchString(cmd.ExpectedIdentity) {
		return policy.Receipt{}, ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	b, err := a.imeBook(ctx)
	if err != nil {
		return policy.Receipt{}, err
	}
	if a.backup != "" {
		return policy.Receipt{}, ErrBackingUp
	}
	e, err := b.entry(cmd.Version)
	if err != nil {
		return policy.Receipt{}, err
	}
	c := cmd.command(policy.Read)
	c.Source, c.Collection, c.IMEVersion = "ime", "personal", cmd.Version
	c.Records = []string{e.Record}
	receipt, _, err := a.policy.Decide(ctx, c)
	return receipt, permissionError(err)
}

// OpenIME 仅读取获准的一版。交付前须再调用 ConfirmDelivery。
func (a *App) OpenIME(ctx context.Context, q IMERef) (IMEOpened, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	b, err := a.imeBook(ctx)
	if err != nil {
		return IMEOpened{}, err
	}
	defer b.proof.close()
	return a.openIME(ctx, b, q)
}

// 当前修订只作并发检查，不能从它推断实际要读取的内容。选定来源后失权就停止。
func (b imeBook) editRef(cmd IMEPrepare) (IMERef, error) {
	if cmd.Base != b.revision() {
		return IMERef{}, ErrConflict
	}
	if cmd.RebuildEmpty {
		if cmd.Base == 0 || cmd.RebuildFrom != 0 || cmd.Read != "" {
			return IMERef{}, ErrInvalid
		}
		return IMERef{}, nil
	}
	n := cmd.Base
	if cmd.RebuildFrom > 0 {
		if cmd.RebuildFrom >= n {
			return IMERef{}, ErrInvalid
		}
		n = cmd.RebuildFrom
	}
	if n == 0 && cmd.Read == "" {
		return IMERef{}, nil
	}
	ref := IMERef{Version: n, Read: cmd.Read}
	if !b.readable(ref) {
		return IMERef{}, ErrDenied
	}
	return ref, nil
}

func (a *App) editSource(ctx context.Context, b imeBook, cmd IMEPrepare) (IMEOpened, error) {
	ref, err := b.editRef(cmd)
	if err != nil || ref.Version == 0 {
		return IMEOpened{}, err
	}
	return a.openIME(ctx, b, ref)
}
