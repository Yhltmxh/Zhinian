package app

import (
	"context"
	"reflect"
	"slices"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 新行按本次签收身份固定，用户不能指定。重启重新核对仍得到同一行号。
func editRowID(id string) string { return checksum([]byte("dictionary-row-v1\x00" + id))[:32] }

// PrepareDictionaryEdit 只在明确要求时接管临时预览。若已有其他预览，须先明确放弃原许可。
// 已保存的状态从版本清单查回，不会由此入口再次保存。
func (a *App) PrepareDictionaryEdit(ctx context.Context, c EditPrepare) (EditPermit, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.prepareDictionaryEdit(ctx, c)
}

func (a *App) prepareDictionaryEdit(ctx context.Context, c EditPrepare) (EditPermit, error) {
	if !c.EditRef.valid() || !digestID.MatchString(c.Check) {
		return EditPermit{}, ErrInvalid
	}
	b, log, err := a.editBook(ctx, c.Session, true)
	if err != nil {
		return EditPermit{}, err
	}
	defer b.proof.close()
	e, err := currentEdit(log, c.EditRef)
	if err != nil {
		return EditPermit{}, err
	}
	if editKeyUsed(log, c.RequestKey) {
		return EditPermit{}, ErrConflict
	}
	d := a.imeDraft
	if a.upload.cancel != nil {
		return EditPermit{}, ErrUploadBusy
	}
	if d != nil && d.head == b.status.Head {
		if d.edit == c.EditRef && d.check == c.Check && d.prepare.Decision == c.Decision {
			if c.Release != d.release {
				return EditPermit{}, ErrConflict
			}
			if _, err := a.policy.Selection(d.grant); err != nil {
				return EditPermit{}, ErrExpired
			}
			return d.editPermit(), nil
		}
		if c.Release != d.grant {
			return EditPermit{}, ErrUploadBusy
		}
	} else if c.Release != "" {
		return EditPermit{}, ErrConflict
	}
	p, err := a.projectEdit(ctx, b, e)
	if err != nil {
		return EditPermit{}, err
	}
	if c.ExpectedIdentity != b.status.Head.Identity || c.ExpectedRevision != b.status.Head.Revision || p.view.Check != c.Check || p.view.Blocked || !b.proof.valid() {
		return EditPermit{}, ErrConflict
	}
	receipt, fresh, err := a.prepareIntake(ctx, c.Decision, "ime", "personal")
	if err != nil {
		return EditPermit{}, err
	}
	if !fresh {
		return EditPermit{}, ErrExpired
	}
	// 原材料已由 app 逐项重读，直接消费同种预览许可，不请求页面回传整表。
	release, err := a.policy.Acquire(ctx, policy.Access{Action: policy.Collect, Grant: receipt.ID, Source: "ime", Collection: "personal"})
	if err != nil {
		return EditPermit{}, permissionError(err)
	}
	release()
	until, err := a.policy.Selection(receipt.ID)
	if err != nil || !b.proof.valid() {
		a.policy.EndSelection(receipt.ID)
		return EditPermit{}, ErrExpired
	}
	d = a.placeIME(IMEPrepare{Decision: c.Decision, Base: e.Data.Base.Version, Read: e.Data.Base.Read}, receipt)
	d.edit, d.check, d.release = c.EditRef, c.Check, c.Release
	d.rows, d.origins, d.adopted, d.until = p.rows, p.origins, p.adopted, until
	return d.editPermit(), nil
}

func (d *imeSelection) editPermit() EditPermit {
	return EditPermit{Head: d.head, Grant: d.grant, Check: d.check, Expires: d.until.UTC()}
}

// 复用手填保存的同一临时槽、版本索引、文件锁和提交路径。待办还要复核签收记录和原差异。
func (a *App) confirmSave(ctx context.Context, b imeBook, d *imeSelection, key string) error {
	if d.edit.ID == "" {
		return a.confirmDraft(ctx, b, d)
	}
	current, events, err := a.editBook(ctx, d.edit.Session, true)
	if err != nil {
		return err
	}
	if current.status.Head != b.status.Head || current.revision() != b.revision() {
		return ErrConflict
	}
	if editKeyUsed(events, key) {
		return ErrConflict
	}
	e, err := currentEdit(events, d.edit)
	if err != nil {
		return err
	}
	b.proof.wants = append(b.proof.wants, current.proof.wants...)
	p, err := a.projectEdit(ctx, b, e)
	if err != nil {
		return err
	}
	if d != a.imeDraft || p.view.Blocked || p.view.Check != d.check || !slices.Equal(d.rows, p.rows) || !reflect.DeepEqual(p.origins, d.origins) || !slices.Equal(p.adopted, d.adopted) {
		return ErrConflict
	}
	return nil
}

// 追问只用人明确指定的本会话保存回执，不沿用其他页恰巧打开的词条。
func (a *App) afterRow(ctx context.Context, b imeBook, p dictionaryPlan) (string, error) {
	if b.revision() == 0 {
		return "", ErrConflict
	}
	ref := b.index.Entries[b.revision()-1].Command.Edit
	if ref.Session != p.session || ref.ID != p.after {
		return "", ErrConflict
	}
	_, log, err := a.editBook(ctx, p.session, false)
	if err != nil {
		return "", err
	}
	e, err := currentEdit(log, ref)
	if err != nil {
		return "", err
	}
	if e.Data.Row != "" && e.Data.Action != "copy" {
		return e.Data.Row, nil
	}
	return editRowID(e.ID), nil
}
