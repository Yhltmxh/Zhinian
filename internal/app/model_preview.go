package app

import (
	"context"
	"reflect"
	"slices"
	"strconv"

	"github.com/Yhltmxh/Zhinian/internal/distill"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ModelPreview 展示唯一的本机演示范围。仅供用户核对，移交前须 ConfirmDelivery。
type ModelPreview struct {
	// Head 固定用户核对时的策略身份和修订。
	Head policy.Head `json:"head"`
	// Scope 由原件、模板与接收方共同确定，不能代替许可。
	Scope string `json:"scope"`
	// Ticket 是本机短时核对凭据，不能用于调用服务。
	Ticket policy.PreviewSeal `json:"ticket"`
	// Recorded 只标明同范围曾有未撤销的决定，重启或到期后不能据此继续。
	Recorded string `json:"recorded"`
	// Approved 只返回仍与当前清单完全一致的模拟决定号，否则为空。
	Approved string `json:"approved"`
	// Simulation 必须为真，表示没有传输或用量产生。
	Simulation bool `json:"simulation"`
	// Recipient 只含本批适用的接收方和模型选项。
	Recipient model.Recipient `json:"recipient"`
	// Template 是独立的步骤指令，不拼入笔记内容。
	Template policy.WordTemplate `json:"template"`
	// Fields 按局部编号列出本批确切输入。
	Fields []policy.Fragment `json:"fields"`
	// 只在本机重读和重新判权，不能把选择号带到模型输入。
	selection IMEMaterials
	// 调用者换入最新修订或自行重算范围不能延长旧响应的有效期。
	head   policy.Head
	scope  string
	ticket policy.PreviewSeal
}

// PreviewModel 根据用户亲选的引用重新读原件，不接受自填正文或模型参数。
// 原件只读，固定失败会按 PinWordSource 登记失联，需重新选择。
func (a *App) PreviewModel(ctx context.Context, q IMEMaterials) (ModelPreview, error) {
	var out ModelPreview
	err := a.withModelPlan(ctx, q, func(v ModelPreview, plan policy.WordPlan) error {
		ticket, approved, err := a.policy.PreviewWords(ctx, v.Head, plan, nil)
		if err != nil {
			return permissionError(err)
		}
		v.Ticket, v.ticket, v.Approved = ticket, ticket, approved
		out = v
		return nil
	})
	return out, err
}

// 编码期间配置或整份笔记都可能变化。重建时同样登记失联，复核全部字段后才移交给已配对页面。
func (a *App) deliverModel(ctx context.Context, v ModelPreview) error {
	if v.Head != v.head || v.Scope != v.scope || v.Ticket != v.ticket {
		return ErrDenied
	}
	return a.withModelPlan(ctx, v.selection, func(current ModelPreview, plan policy.WordPlan) error {
		if current.Head != v.Head {
			return ErrDenied
		}
		ticket, approved, err := a.policy.PreviewWords(ctx, current.Head, plan, &v.ticket)
		if err != nil {
			return permissionError(err)
		}
		current.Ticket, current.ticket, current.Approved = ticket, ticket, approved
		if !reflect.DeepEqual(current, v) {
			return ErrConflict
		}
		return nil
	})
}

// 先在应用锁外固定一篇笔记，取锁后只按当前授权和设置构造请求。
// 释放句柄前完成核对，回调不能等待用户或执行传输。
func (a *App) withModelPlan(ctx context.Context, q IMEMaterials, apply func(ModelPreview, policy.WordPlan) error) error {
	if len(q.Fields) == 0 || len(q.Fields) > 65 {
		return ErrInvalid
	}
	q.Fields = slices.Clone(q.Fields)
	a.imePin.Lock()
	defer a.imePin.Unlock()
	s, err := a.pinOne(ctx, q.IMENote)
	if err != nil {
		return err
	}
	defer s.Close()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return ErrStopped
	}
	status, err := a.policy.Status()
	if err != nil {
		return permissionError(err)
	}
	fields, err := q.selected(s.Fields(status))
	if err != nil {
		return err
	}
	proof, err := s.ModelProof(fields)
	if err != nil {
		return permissionError(err)
	}
	recipient, err := a.simulation.Resolve(a.data)
	if err != nil {
		return modelError(err)
	}
	v := ModelPreview{Head: status.Head, Simulation: true, Recipient: recipient, Template: distill.WordTemplate(), selection: q}
	for i, f := range fields {
		v.Fields = append(v.Fields, policy.Fragment{Ref: "s" + strconv.Itoa(i+1), Field: f.Kind, Text: f.Text})
	}
	plan, err := proof.Bind(v.Fields, v.Template, recipient.Fingerprint())
	if err != nil {
		return permissionError(err)
	}
	v.Scope = plan.Digest()
	v.Recorded = status.RecordedSimulation(v.Scope)
	v.head, v.scope = v.Head, v.Scope
	if err := a.checkFields(ctx, s, status.Head, fields, true); err != nil {
		return err
	}
	return apply(v, plan)
}
