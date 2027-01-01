package app

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 以会话分开存放已同意在本机保存的拟改项。保存状态只查词表清单，不做第二次提交。
type editEvent struct {
	// EditRef 对应命令签收后的修订。
	EditRef
	// Key 与 Hash 一起区分重交和同键改参。
	Key string `json:"key"`
	// Hash 不含可读原句。
	Hash string `json:"hash"`
	// Data 仅保留对象引用和拟改项。
	Data editData `json:"data"`
	// Cancelled 一旦成立不能恢复为待确认。
	Cancelled bool `json:"cancelled,omitzero"`
}

func editMark(events []editEvent) []byte {
	raw, err := json.Marshal(events)
	if err != nil {
		return nil
	}
	return []byte(`"` + checksum(raw) + `"`)
}

func editID(session, key string) string {
	return checksum([]byte("dictionary-work-v1\x00" + session + "\x00" + key))
}

// 读取前先核对会话。只有明确允许在本机会话中保存的待办才共用会话保存权。
func (a *App) editBook(ctx context.Context, session string, write bool) (imeBook, []editEvent, error) {
	if err := a.canChat(); err != nil {
		return imeBook{}, nil, err
	}
	b, err := a.imeBook(ctx)
	if err != nil {
		return imeBook{}, nil, err
	}
	s := a.chatSession(b.status, session)
	if !digestID.MatchString(session) || s.Read == "" || write && s.Store == "" {
		return imeBook{}, nil, ErrDenied
	}
	access := policy.Access{Source: "chat", Collection: "offline", Action: policy.Read, Grant: s.Read, Record: session}
	release, err := a.policy.Acquire(ctx, access)
	if err != nil {
		return imeBook{}, nil, permissionError(err)
	}
	defer release()
	b.proof.wants = append(b.proof.wants, access)
	events, err := a.editLog(session)
	if err != nil {
		return imeBook{}, nil, err
	}
	for _, item := range b.index.Entries {
		r := item.Command.Edit
		if r.Session != session {
			continue
		}
		e, err := currentEdit(events, r)
		if err != nil || e.Cancelled {
			return imeBook{}, nil, ErrStorage
		}
	}
	return b, events, nil
}

// 和审阅记录一样，独立标记最多可落后一代，不能靠恢复旧文件重新启用已取消的操作。
func (a *App) editLog(session string) ([]editEvent, error) {
	snap, err := a.data.ReadSnapshot("ime-edits", session)
	mark, me := a.data.ReadSnapshot("identity", "edit-"+session)
	missing := errors.Is(me, os.ErrNotExist)
	if errors.Is(err, os.ErrNotExist) && missing {
		return nil, nil
	}
	var log []editEvent
	if err != nil || json.Unmarshal(snap.Body, &log, json.RejectUnknownMembers(true)) != nil || uint64(len(log)) != snap.Revision {
		return nil, ErrStorage
	}
	if missing {
		if snap.Revision != 1 {
			return nil, ErrStorage
		}
	} else if me != nil || mark.Revision > snap.Revision || snap.Revision-mark.Revision > 1 || !bytes.Equal(mark.Body, editMark(log[:mark.Revision])) {
		return nil, ErrStorage
	}
	keys := map[string]bool{}
	last := map[string]editEvent{}
	for _, e := range log {
		prev := last[e.ID]
		if !e.EditRef.valid() || e.Session != session || !commandKey.MatchString(e.Key) || keys[e.Key] || !digestID.MatchString(e.Hash) || prev.Cancelled || e.Revision != prev.Revision+1 || e.Revision == 1 && (e.ID != editID(session, e.Key) || e.Cancelled) {
			return nil, ErrStorage
		}
		keys[e.Key] = true
		last[e.ID] = e
	}
	return log, nil
}

func currentEdit(log []editEvent, ref EditRef) (editEvent, error) {
	for i := len(log) - 1; i >= 0; i-- {
		e := log[i]
		if e.ID == ref.ID {
			if e.EditRef != ref {
				return editEvent{}, ErrConflict
			}
			return e, nil
		}
	}
	return editEvent{}, ErrNotFound
}

// 在同一提交锁内复核会话保存和读权、原件、候选审阅和所有其他依赖的许可。
func (a *App) appendEdit(ctx context.Context, b imeBook, log []editEvent, e editEvent) error {
	events := append(log, e)
	body, err := json.Marshal(events)
	if err != nil || len(body) > local.SnapshotLimit || !e.Cancelled && len(body) > local.SnapshotLimit/2 {
		return ErrCapacity
	}
	if a.chatSession(b.status, e.Session).Store == "" {
		return ErrDenied
	}
	release, err := a.policy.AcquireReads(ctx, b.status.Head, b.proof.wants)
	if err != nil {
		return permissionError(err)
	}
	defer release()
	if !b.proof.valid() {
		return ErrConflict
	}
	name := "edit-" + e.Session
	n := uint64(len(log))
	if n > 0 {
		mark, me := a.data.ReadSnapshot("identity", name)
		if errors.Is(me, os.ErrNotExist) || me == nil && mark.Revision < n {
			if _, err = a.data.SaveSnapshot("identity", name, n-1, editMark(log)); err != nil {
				return ErrStorage
			}
		} else if me != nil || mark.Revision != n || !bytes.Equal(mark.Body, editMark(log)) {
			return ErrStorage
		}
	}
	if !b.proof.valid() {
		return ErrConflict
	}
	a.imeProgress++
	if _, err = a.data.SaveSnapshot("ime-edits", e.Session, n, body); err != nil {
		return ErrStorage
	}
	if _, err = a.data.SaveSnapshot("identity", name, n, editMark(events)); err != nil {
		return ErrStorage
	}
	return nil
}

func (c EditCommand) valid() bool {
	if !digestID.MatchString(c.Session) || !commandKey.MatchString(c.RequestKey) || !digestID.MatchString(c.ExpectedIdentity) || utf8.RuneCountInString(c.Change.Text) > 256 || len(c.Change.Code) > 512 || strings.ContainsAny(c.Change.Text+c.Change.Code, "\x00\n\r\t") {
		return false
	}
	if c.ID == "" {
		return c.Revision == 0 && c.Check != "" && len(c.Check) <= 2200 && (c.Target == "" || digestID.MatchString(c.Target))
	}
	return c.EditRef.valid() && c.Check == "" && c.Target == "" && (c.Change == (chat.Change{Action: "cancel"}) || c.Change.Action == "correct" && c.Change.Kind == "")
}

// ChangeDictionary 经本机用户确认后签收拟改项。重交只查回原引用，不重做命令。
func (a *App) ChangeDictionary(ctx context.Context, c EditCommand) (EditRef, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.changeDictionary(ctx, c)
}
func (a *App) changeDictionary(ctx context.Context, c EditCommand) (EditRef, error) {
	if !c.valid() {
		return EditRef{}, ErrInvalid
	}
	b, log, err := a.editBook(ctx, c.Session, false)
	if err != nil {
		return EditRef{}, err
	}
	defer b.proof.close()
	raw, err := json.Marshal(c)
	if err != nil {
		return EditRef{}, ErrInvalid
	}
	hash := checksum(raw)
	for _, e := range log {
		if e.Key == c.RequestKey {
			if e.Hash != hash {
				return EditRef{}, ErrConflict
			}
			return e.EditRef, nil
		}
	}
	if b.status.HasDecision(c.RequestKey) {
		return EditRef{}, ErrConflict
	}
	if a.chatSession(b.status, c.Session).Store == "" {
		return EditRef{}, ErrDenied
	}
	if b.status.Head.Identity != c.ExpectedIdentity || b.status.Head.Revision != c.ExpectedRevision {
		return EditRef{}, ErrConflict
	}
	e := editEvent{EditRef: c.EditRef, Key: c.RequestKey, Hash: hash}
	if c.ID == "" {
		e.ID = editID(c.Session, c.RequestKey)
		v, err := a.recheckDictionary(ctx, c.Session, c.Check, b.proof)
		if err != nil {
			return EditRef{}, err
		}
		e.Data, err = a.editTarget(b, v, c)
		if err != nil {
			return EditRef{}, err
		}
	} else {
		old, err := currentEdit(log, c.EditRef)
		if err != nil {
			return EditRef{}, err
		}
		if old.Cancelled || editReceipt(b, c.EditRef) != nil {
			return EditRef{}, ErrConflict
		}
		e.Data = old.Data
		e.Cancelled = c.Change.Action == "cancel"
		if e.Cancelled {
			// 取消仅保留起点和命令摘要，预留的空间无需再次容纳正文和来源。
			e.Data = editData{Base: old.Data.Base}
		} else {
			if c.Change.Text == "" || c.Change.Code == "" {
				return EditRef{}, ErrInvalid
			}
			e.Data.Text, e.Data.Code = &c.Change.Text, &c.Change.Code
		}
	}
	e.Revision++
	if !e.Cancelled {
		if _, err = a.projectEdit(ctx, b, e); err != nil {
			return EditRef{}, err
		}
	}
	if err = a.appendEdit(ctx, b, log, e); err != nil {
		return EditRef{}, err
	}
	if d := a.imeDraft; d != nil && c.ID != "" && d.edit == c.EditRef {
		a.dropIME()
	}
	return e.EditRef, nil
}

func editKeyUsed(log []editEvent, key string) bool {
	for _, entry := range log {
		if entry.Key == key {
			return true
		}
	}
	return false
}
