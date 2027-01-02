package app

import (
	"context"
	"encoding/json/v2"
	"errors"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/ime"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// EditRef 在两个页面标识同一项本机待办。初次请求只指定会话。
type EditRef struct {
	// Session 为用户选定的已获准会话。
	Session string `json:"session"`
	// ID 从首次命令生成，纠正和重启后不变。
	ID string `json:"id,omitzero"`
	// Revision 逐次确认，不能自动换用另一页的修订。
	Revision uint64 `json:"revision,omitzero"`
}

func (r EditRef) valid() bool {
	return digestID.MatchString(r.Session) && digestID.MatchString(r.ID) && r.Revision > 0
}

// EditCommand 经用户明确同意后在原会话签收一项待办、更正或取消。不会保存词表。
type EditCommand struct {
	// Decision 绑定当前主体、授权修订与本次命令键。
	Decision
	// EditRef 纠正与取消时必须准确指定原待办。
	EditRef
	// Check 仅首次签收时绑定已核对的查询。
	Check string `json:"check,omitzero"`
	// Target 对已有行或建议明确指向本次查询里的一条结果。
	Target string `json:"target,omitzero"`
	// Change 首次沿用原操作。correct 明确提交本条完整词面和编码，cancel 只带动作。
	Change chat.Change `json:"change"`
}

// EditPrepare 明确要求核对整版待保存结果。不能用查询或打开待办触发。
type EditPrepare struct {
	// Decision 为本次单独的临时预览许可。
	Decision
	// EditRef 固定用户看到的修订。
	EditRef
	// Check 绑定刚核对的原件、差异和冲突。
	Check string `json:"check"`
	// Release 仅在明确放弃先前预览时传回原许可。
	Release string `json:"release,omitzero"`
}

// EditPermit 只说明可以提交当次核对，不自动保存或授予读权。
type EditPermit struct {
	// Head 在预览许可生效时推进，其他授权变更后须重新核对。
	Head policy.Head `json:"head"`
	// Grant 为临时预览号，随进程退出或超时失效。
	Grant string `json:"grant"`
	// Check 绑定待办差异。
	Check string `json:"check"`
	// Expires 为单次预览的最晚提交时间。
	Expires time.Time `json:"expires"`
}

// EditStatus 不含原句或词条。已保存状态只按版本清单中落稳的回执认定。
type EditStatus struct {
	// EditRef 对应最后签收的修订。
	EditRef
	// State 区分待确认、已取消、已保存、已过期和暂不可核实。
	State string `json:"state"`
	// Base 是用户签收时的版本，不随当前版本变化。
	Base uint64 `json:"base"`
	// Receipt 只指向已经落稳的一版，阅读正文需另准。
	Receipt *IMESaved `json:"receipt,omitzero"`
}

// DictionaryEdits 提供两页共享的本机会话待办与结果清单。交付前须 ConfirmDelivery。
type DictionaryEdits struct {
	// Head 只在同一授权修订下展示。
	Head policy.Head `json:"head"`
	// Session 仅列出当前选定会话。
	Session string `json:"session"`
	// Items 以最近一次签收为先，修订变化后须按新引用打开。
	Items []EditStatus `json:"items"`
	// Preview 仅提示有一个已占用的临时预览，不能凭此保存。
	Preview string `json:"preview,omitzero"`
}

// EditConflict 给出整表冲突的双方。确认保留时包括与本次修改无关的旧重码。
type EditConflict struct {
	// Notice 带原始行号和原因。
	ime.Notice
	// Left 是提示所在行。
	Left ime.Row `json:"left"`
	// Right 是关联行。
	Right ime.Row `json:"right"`
}

// DictionaryEdit 逐项列出变动和选用行差异。不可读或已结束时只返回状态。
type DictionaryEdit struct {
	// EditStatus 保留本次任务修订和起点。
	EditStatus
	// Head 为本次核对的授权修订。
	Head policy.Head `json:"head"`
	// Before 是原行，新增时为空，复制时指向被复制行。
	Before *ime.Row `json:"before,omitzero"`
	// After 包含本次修改后的选用状态。
	After *ime.Row `json:"after,omitzero"`
	// Trace 展示原建议与获准出处，更正词面不解除限制。
	Trace *IMETrace `json:"trace,omitzero"`
	// Action 区分新增、采用、编辑、排除、恢复和复制。
	Action string `json:"action,omitzero"`
	// Changes 按 ime.Diff 只比较选用行。
	Changes *ime.Difference `json:"changes,omitzero"`
	// Errors 与手填整表共用诊断码。
	Errors []ime.Issue `json:"errors"`
	// Conflicts 来自手填整表预览，必须按整版核对。
	Conflicts []EditConflict `json:"conflicts"`
	// Relations 只列与本项有关的当前冲突。
	Relations []IMERelation `json:"relations"`
	// Polyphonic 是请用户复核的常见多音字。
	Polyphonic string `json:"polyphonic,omitzero"`
	// Keep 普通手填冲突须单独确认保留。
	Keep bool `json:"keep"`
	// Blocked 存在缺项、重复或受限冲突，不可保存。
	Blocked bool `json:"blocked"`
	// Check 只绑定本次变化，不作为读取或写入许可。
	Check string `json:"check,omitzero"`
}

// 只记一处改变，不保存整表或另一份原建议。未提供的值从核实后的原行读取。
type editData struct {
	// Base 绑定签收时的版本和原读权。
	Base IMERef `json:"base"`
	// Action 纠正时保持原动作与来源。
	Action string `json:"action"`
	// Kind 是被选条目的原类型，不能在纠正时切换。
	Kind string `json:"kind"`
	// Row 仅在编辑、复制原行时使用。
	Row string `json:"row,omitzero"`
	// Suggestion 锁定已恢复待审的原批次、项号和决定修订。
	Suggestion *imeSuggestion `json:"suggestion,omitzero"`
	// Text 是用户明示的新词面，空串用于显示待纠正的错误。
	Text *string `json:"text,omitzero"`
	// Code 是用户明示的新编码。
	Code *string `json:"code,omitzero"`
}

func editReceipt(b imeBook, r EditRef) *IMESaved {
	for i, e := range b.index.Entries {
		if e.Command.Edit == r {
			return &IMESaved{Version: uint64(i + 1), Grant: e.Store}
		}
	}
	return nil
}
func (e editEvent) status(b imeBook) EditStatus {
	s := EditStatus{EditRef: e.EditRef, Base: e.Data.Base.Version, State: "pending"}
	switch {
	case e.Cancelled:
		s.State = "cancelled"
	case editReceipt(b, e.EditRef) != nil:
		s.State = "saved"
		s.Receipt = editReceipt(b, e.EditRef)
	case b.revision() != s.Base:
		s.State = "stale"
	case b.ref(s.Base) != e.Data.Base:
		s.State = "restricted"
	}
	return s
}

// ListDictionaryEdits 不读取词表正文，也不占用或替换限时预览。
func (a *App) ListDictionaryEdits(ctx context.Context, session string) (DictionaryEdits, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.listEdits(ctx, session)
}

func (a *App) listEdits(ctx context.Context, session string) (DictionaryEdits, error) {
	b, events, err := a.editBook(ctx, session, false)
	if err != nil {
		return DictionaryEdits{}, err
	}
	defer b.proof.close()
	out := DictionaryEdits{Head: b.status.Head, Session: session}
	if d := a.imeDraft; d != nil && d.head == out.Head {
		out.Preview = d.grant
	}
	seen := map[string]bool{}
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if !seen[e.ID] {
			seen[e.ID] = true
			out.Items = append(out.Items, e.status(b))
		}
	}
	return out, nil
}

// OpenDictionaryEdit 按原引用重建差异，不自动移到新版。交付前须 ConfirmDelivery。
func (a *App) OpenDictionaryEdit(ctx context.Context, r EditRef) (DictionaryEdit, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	proof := newIMEProof()
	defer proof.close()
	return a.openEdit(ctx, r, proof)
}

func (a *App) openEdit(ctx context.Context, r EditRef, proof *imeProof) (DictionaryEdit, error) {
	b, events, err := a.editBook(ctx, r.Session, false)
	if err != nil {
		return DictionaryEdit{}, err
	}
	b.proof = proof
	e, err := currentEdit(events, r)
	if err != nil {
		return DictionaryEdit{}, err
	}
	v := DictionaryEdit{EditStatus: e.status(b), Head: b.status.Head}
	if v.State != "pending" {
		return v, nil
	}
	result, err := a.projectEdit(ctx, b, e)
	if err != nil {
		if proof.stale {
			return DictionaryEdit{}, ErrConflict
		}
		if errors.Is(err, ErrDenied) || errors.Is(err, ErrDirectory) || errors.Is(err, ErrConflict) {
			v.State = "restricted"
			return v, nil
		}
		return DictionaryEdit{}, err
	}
	return result.view, nil
}

// 计算只绑定差异。其他决定会推进全局权限修订，二者由独立的确认字段复核。
func editDigest(v DictionaryEdit) string {
	v.Head = policy.Head{}
	v.Check = ""
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return checksum(raw)
}
