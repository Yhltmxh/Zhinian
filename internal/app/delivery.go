package app

import (
	"context"
	"encoding/json/v2"
	"reflect"
	"slices"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ConfirmDelivery 在慢读取或编码结束后，核对本次由业务入口产生的原始返回值。
// 仅用于这些内容的最后移交，不能授权另一次读取。停服、修订变化或清单失效时
// 调用方必须丢弃整份结果。核对词表发现成品外改时给原任务补记暂停。
// 成功即视为传输已接管，不持锁等待连接。
func (a *App) ConfirmDelivery(ctx context.Context, result any) error {
	if v, ok := result.(IMECandidates); ok {
		return a.deliverCandidates(ctx, v)
	}
	if v, ok := result.(ModelPreview); ok {
		return a.deliverModel(ctx, v)
	}
	if v, ok := result.(IMEFields); ok {
		return a.deliverFields(ctx, v)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return ErrStopped
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// 长期读权只随策略身份或修订变化。临时清单还有到期、签收等独立失效条件。
	var before policy.Head
	switch v := result.(type) {
	case Chats:
		current, err := a.listChats(ctx, v.titles)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(v, current) {
			return ErrConflict
		}
		before = v.Head
	case DictionaryEdits:
		current, err := a.listEdits(ctx, v.Session)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(current, v) {
			return ErrConflict
		}
		before = v.Head
	case DictionaryEdit:
		proof := newIMEProof()
		defer proof.close()
		current, err := a.openEdit(ctx, v.EditRef, proof)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(current, v) || !proof.valid() {
			return ErrConflict
		}
		before = v.Head
	case DictionaryView:
		proof := newIMEProof()
		defer proof.close()
		current, err := a.dictionaryWithProof(ctx, v.plan, proof)
		if err != nil {
			return err
		}
		if v.Proposal != nil {
			current, err = a.attachMaintenance(ctx, current, proof)
			if err != nil {
				return err
			}
		}
		if !reflect.DeepEqual(v, current) {
			return ErrConflict
		}
		// 慢读取或重算期间临时接收可能到期，直到核对完整视图后才交接并释放原件。
		if err = a.policy.CheckLookup(v.Session, v.Intake, false); err != nil {
			return permissionError(err)
		}
		if !proof.valid() {
			return ErrConflict
		}
		before = v.Head
	case ChatJobs:
		current, err := a.listChatJobs(ctx)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(v, current) {
			return ErrConflict
		}
		before = v.Head
	case ChatProgress:
		return a.confirmChatProgress(ctx, v)
	case ChatView:
		current, err := a.chatTurns(ctx, v.Session.ID)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(v, current) {
			return ErrConflict
		}
		before = v.Head
	case ChatPreview:
		current, _, _, err := a.previewChat(ctx, v.query, &v.Ticket)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(v, current) {
			return ErrConflict
		}
		before = v.Head
	case ModelJobs:
		// 取消推进任务修订，迟到回执只变更用量，两者都可能保持策略修订不变。
		current, err := a.listModelJobs(ctx)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(v, current) {
			return ErrConflict
		}
		before = v.Head
	case IMENotes:
		if v.Head != v.head {
			return ErrDenied
		}
		d, _ := a.location("vault", v.Head.Identity)
		if d.ID == "" || d.ID != v.root {
			return ErrDirectory
		}
		before = v.Head
	case IMEExportPreview:
		proof := newIMEProof()
		defer proof.close()
		plan, err := a.imePlan(ctx, v.Query, proof)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(plan.preview(), v) || !proof.valid() {
			return ErrConflict
		}
		before = policy.Head{Identity: v.Query.ExpectedIdentity, Revision: v.Query.ExpectedRevision}
	case IMEExports:
		current, err := a.listIMEExports(ctx)
		if err != nil {
			return err
		}
		if v.Head != current.Head || v.Revision != current.Revision || v.Target != current.Target || v.Latest != current.Latest ||
			v.Blocked != current.Blocked || v.Needed != current.Needed || !slices.Equal(v.Jobs, current.Jobs) {
			return ErrConflict
		}
		before = v.Head
	case IMEComparison:
		proof := newIMEProof()
		defer proof.close()
		current, err := a.compareIME(ctx, v.IMECompare, proof)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(current, v) || !proof.valid() {
			return ErrDenied
		}
		before = v.Head
	case IMEHistory:
		b, err := a.imeBook(ctx)
		if err != nil {
			return err
		}
		if v.Head != b.status.Head || v.Revision != b.revision() || !slices.Equal(v.Versions, b.history().Versions) {
			return ErrConflict
		}
		before = v.Head
	case IMEOpened:
		b, err := a.imeBook(ctx)
		if err != nil {
			return err
		}
		defer b.proof.close()
		if v.Head != b.status.Head || !b.readable(v.IMERef) {
			return ErrDenied
		}
		if v.Revision != b.revision() {
			return ErrConflict
		}
		current, err := a.openIME(ctx, b, v.IMERef)
		if err != nil {
			return err
		}
		// 返回对象含可变的行和出处。公开引用可被调用者替换，必须核实交接的整份结果。
		if !reflect.DeepEqual(current, v) || !b.proof.valid() {
			return ErrDenied
		}
		before = v.Head
	case IMEPreview:
		// 接收后到编码完成之间仍可撤销，过期或已用作保存的预览也不能再次交付。
		if err := a.checkIMEIntake(v.Grant); err != nil {
			return err
		}
		b, err := a.imeBook(ctx)
		if err != nil {
			return err
		}
		defer b.proof.close()
		raw, err := json.Marshal(v)
		if err != nil || checksum(raw) != a.imeDraft.response || v.Version != b.revision()+1 {
			return ErrConflict
		}
		if err := a.confirmDraft(ctx, b, a.imeDraft); err != nil {
			return err
		}
		if _, err := a.policy.Selection(v.Grant); err != nil {
			return permissionError(err)
		}
		before = a.imeDraft.head
	case Preview:
		if _, err := a.selection(v.ID); err != nil {
			return err
		}
		return ctx.Err()
	case ArchiveDetail:
		before = v.head
	case SampleView:
		// 同一会话新增受限项目版本时，权限修订可能没变，整份旧清单仍须重新筛选。
		if v.source != a.archive || v.importVersion != a.importVersion {
			return ErrConflict
		}
		before = v.Head
	case Catalog:
		before = v.head
	case PermissionView:
		// 接收到期和预检释放不会增加修订，仍须逐项核对。
		current, err := a.permissionsLocked()
		if err != nil {
			return err
		}
		if v.Head != current.Head || !slices.Equal(v.Grants, current.Grants) || !slices.Equal(v.Previews, current.Previews) {
			return ErrDenied
		}
		return ctx.Err()
	case BackupPanel:
		// 后台可能在清单生成后才发现备份区异常，原入口和消息引用必须一起停用。
		if a.backupBlocked {
			return ErrStorage
		}
		if a.backupTarget() != v.Target {
			return ErrDirectory
		}
		before = v.Head
	case MessageList:
		if !v.IMEUnavailable {
			head, refs, err := a.imeMessageRefs(ctx)
			if err != nil {
				return err
			}
			if head != v.imeHead {
				return ErrDenied
			}
			if !slices.Equal(v.imeRefs, refs) {
				return ErrConflict
			}
		}
		if v.BackupsUnavailable {
			// 备份来源不可用不影响已单独核实的其他来源。
			return ctx.Err()
		}
		if a.backupBlocked {
			return ErrStorage
		}
		if a.backupTarget().ID != v.backupTarget {
			return ErrDirectory
		}
		before = v.backupHead
	case Locations:
		before = v.Head
	case DirectoryView:
		d, _ := a.location(v.kind, v.head.Identity)
		if d.ID == "" || d.ID != v.ID || !a.sameSource(v) {
			return ErrDirectory
		}
		before = v.head
	default:
		return ErrDenied
	}
	current, err := a.policy.Head()
	if err != nil {
		return permissionError(err)
	}
	if before != current {
		return ErrDenied
	}
	return ctx.Err()
}
