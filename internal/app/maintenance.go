package app

import (
	"context"
	"time"
)

// MaintenanceDecision 只接受人对本机临时差异的选择，不接收词面、编码、来源或模型参数。
type MaintenanceDecision struct {
	// Decision 固定本次决定的主体、修订和命令键。
	Decision
	// Session 必须是创建临时差异的原会话。
	Session string `json:"session"`
	// Intake 每句话独立，改口后旧号失效。
	Intake string `json:"intake"`
	// Check 绑定本次完整变化和冲突。
	Check string `json:"check"`
	// Choice 只允许取消、留作待办或确认保存。
	Choice string `json:"choice"`
	// Keep 只在用户另行勾选保留重码时为真。
	Keep bool `json:"keep"`
}

type maintenanceDraft struct {
	intake, check string
	command       EditCommand
	expiry        *time.Timer
}

func (a *App) dismissMaintenance(session string) {
	if d, ok := a.maintenance[session]; ok {
		d.expiry.Stop()
		delete(a.maintenance, session)
	}
}

// 只临时保留单条拟改值与本机引用，不保存查询原句、整表或建议正文。到期与旧查询一道失效。
func (a *App) offerMaintenance(ctx context.Context, v DictionaryView, selected string) (DictionaryView, error) {
	old := a.maintenance[v.Session]
	a.dismissMaintenance(v.Session)
	if v.Change.Action == "" || v.Status != "ok" && v.Status != "absent" {
		return v, nil
	}
	if v.Action != "add" {
		if selected == "" {
			if v.Partial || len(v.Entries)+len(v.Candidates) != 1 {
				return v, nil
			}
			if len(v.Entries) == 1 {
				selected = v.Entries[0].Ref
			} else {
				selected = v.Candidates[0].Ref
			}
		}
		for _, c := range v.Candidates {
			if c.Ref == selected && (c.State != "pending" || c.Review == "") {
				return v, nil
			}
		}
	}
	key := v.Intake[:32]
	if old.intake != "" && old.command.Target == selected && old.command.Change.Action == v.Change.Action && old.command.ExpectedRevision == v.Head.Revision {
		key = old.command.RequestKey
	}
	cmd := EditCommand{Decision: Decision{ExpectedIdentity: v.Head.Identity, ExpectedRevision: v.Head.Revision, RequestKey: key}, EditRef: EditRef{Session: v.Session}, Target: selected, Check: v.Check, Change: v.Change}
	proof := newIMEProof()
	defer proof.close()
	proposal, err := a.projectMaintenance(ctx, v, cmd, proof)
	if err != nil {
		return DictionaryView{}, err
	}
	if a.maintenance == nil {
		a.maintenance = make(map[string]maintenanceDraft)
	}
	session, intake := v.Session, v.Intake
	expiry := time.AfterFunc(15*time.Minute, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.maintenance[session].intake == intake {
			delete(a.maintenance, session)
		}
	})
	a.maintenance[session] = maintenanceDraft{intake: intake, check: proposal.Check, command: cmd, expiry: expiry}
	v.Proposal = &proposal
	return v, nil
}

func (a *App) projectMaintenance(ctx context.Context, v DictionaryView, c EditCommand, proof *imeProof) (DictionaryEdit, error) {
	if !c.valid() || c.Session != v.Session || v.Check != c.Check {
		return DictionaryEdit{}, ErrInvalid
	}
	b, events, err := a.editBook(ctx, v.Session, true)
	if err != nil {
		return DictionaryEdit{}, err
	}
	if editKeyUsed(events, c.RequestKey) || b.status.HasDecision(c.RequestKey) {
		return DictionaryEdit{}, ErrConflict
	}
	proof.wants = append(proof.wants, b.proof.wants...)
	b.proof = proof
	data, err := a.editTarget(b, v, c)
	if err != nil {
		return DictionaryEdit{}, err
	}
	ref := EditRef{Session: c.Session, ID: editID(c.Session, c.RequestKey), Revision: 1}
	p, err := a.projectEdit(ctx, b, editEvent{EditRef: ref, Data: data})
	return p.view, err
}

func (a *App) attachMaintenance(ctx context.Context, v DictionaryView, proof *imeProof) (DictionaryView, error) {
	d, ok := a.maintenance[v.Session]
	if !ok || d.intake != v.Intake {
		return v, nil
	}
	p, err := a.projectMaintenance(ctx, v, d.command, proof)
	if err != nil {
		return DictionaryView{}, err
	}
	if p.Check != d.check {
		return DictionaryView{}, ErrConflict
	}
	v.Proposal = &p
	return v, nil
}

// FinishMaintenance 在同一提交锁内重算当前预览，分别签收记录、准备整表和另存新版。
// 一旦签收，失败也只按同一待办续查。没有批准时绝不替换别页的预览。
func (a *App) FinishMaintenance(ctx context.Context, c MaintenanceDecision) (EditStatus, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !commandKey.MatchString(c.RequestKey) || !digestID.MatchString(c.Intake) || !digestID.MatchString(c.Check) || c.Keep && c.Choice != "save" {
		return EditStatus{}, ErrInvalid
	}
	b, events, err := a.editBook(ctx, c.Session, false)
	if err != nil {
		return EditStatus{}, err
	}
	defer b.proof.close()
	// 同一决定在重启后也只能取回原命令的版本回执。
	saveKey := chatDigest(c)[:32]
	for _, item := range b.index.Entries {
		cmd := item.Command
		if c.Choice == "save" && cmd.RequestKey == saveKey && cmd.Edit.Session == c.Session && cmd.Check == c.Check {
			e, err := currentEdit(events, cmd.Edit)
			if err != nil {
				return EditStatus{}, err
			}
			return e.status(b), nil
		}
	}
	d, ok := a.maintenance[c.Session]
	if !ok || d.intake != c.Intake || d.check != c.Check || c.ExpectedIdentity != b.status.Head.Identity || c.ExpectedRevision != b.status.Head.Revision {
		return EditStatus{}, ErrConflict
	}
	if c.Choice == "cancel" {
		a.dismissMaintenance(c.Session)
		return EditStatus{EditRef: EditRef{Session: c.Session, ID: editID(c.Session, d.command.RequestKey), Revision: 1}, Base: b.revision(), State: "cancelled"}, nil
	}
	if c.Choice != "save" && c.Choice != "later" {
		return EditStatus{}, ErrInvalid
	}
	v, err := a.recheckDictionary(ctx, c.Session, d.command.Check, b.proof)
	if err != nil {
		return EditStatus{}, err
	}
	p, err := a.projectMaintenance(ctx, v, d.command, b.proof)
	if err != nil {
		return EditStatus{}, err
	}
	if p.Check != c.Check || c.Choice == "save" && (p.Blocked || p.Keep != c.Keep) {
		return EditStatus{}, ErrConflict
	}
	if c.Choice == "save" && (a.upload.cancel != nil || a.imeDraft != nil && a.imeDraft.head == b.status.Head) {
		return EditStatus{}, ErrUploadBusy
	}
	ref, err := a.changeDictionary(ctx, d.command)
	if err != nil {
		return EditStatus{}, err
	}
	a.dismissMaintenance(c.Session)
	if ref != p.EditRef {
		return EditStatus{}, ErrConflict
	}
	if c.Choice == "later" {
		return p.EditStatus, nil
	}
	permit, err := a.prepareDictionaryEdit(ctx, EditPrepare{Decision: c.Decision, EditRef: ref, Check: c.Check})
	if err != nil {
		return EditStatus{}, err
	}
	save := IMESave{Edit: ref, Check: c.Check, Grant: permit.Grant, Keep: c.Keep, Decision: Decision{ExpectedIdentity: permit.Head.Identity, ExpectedRevision: permit.Head.Revision, RequestKey: saveKey}}
	receipt, err := a.saveIME(ctx, save)
	if err != nil {
		return EditStatus{}, err
	}
	result := p.EditStatus
	result.State, result.Receipt = "saved", &receipt
	return result, nil
}
