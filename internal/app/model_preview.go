package app

import (
	"context"
	"reflect"
	"slices"
	"strconv"

	"github.com/Yhltmxh/Zhinian/internal/distill"
	"github.com/Yhltmxh/Zhinian/internal/library"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ModelPreview 展示一次本机请求范围。仅供用户核对，移交前须 ConfirmDelivery。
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
	// Simulation 为真时沿用旧演示清单，不能向 DeepSeek 派发。
	Simulation bool `json:"simulation"`
	// Offline 标明允许另行提交离线任务，正式请求单独核对接收方的 live 模式。
	Offline bool `json:"offline,omitzero"`
	// Existing 指向仍可续验或核实正式结果的原任务，实际使用仍须验权。
	Existing string `json:"existing,omitzero"`
	// Pending 表示重叠尝试的送达或保存尚待核对，不能派发。
	Pending bool `json:"pending,omitzero"`
	// Retry 绑定已知失败或送达后无法取回的证据。新派发前须提示风险并由用户另行确认。
	Retry string `json:"retry,omitzero"`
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
	err := a.withModelPlan(ctx, q, func(v ModelPreview, plan policy.ModelPlan) error {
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
	return a.withModelPlan(ctx, v.selection, func(current ModelPreview, plan policy.ModelPlan) error {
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

// 只供同一操作持有原件期间构造当前预览，或在选项无法核实时查回旧回执。
type modelInput struct {
	selection IMEMaterials
	fields    []library.WordField
	status    policy.Status
	proof     policy.NoteProof
}

// 先在应用锁外固定一篇笔记，取锁后分别核对目录和用途。
// 回调仅可在放开应用锁后同步交接一次获准请求，等待用户或回复前须先释放原件。
func (a *App) withModelInput(ctx context.Context, q IMEMaterials, apply func(modelInput) error) error {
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
	if err := a.checkFields(ctx, s, status.Head, fields, true); err != nil {
		return err
	}
	return apply(modelInput{selection: q, fields: fields, proof: proof, status: status})
}

func (a *App) withModelPlan(ctx context.Context, q IMEMaterials, apply func(ModelPreview, policy.ModelPlan) error) error {
	return a.withModelInput(ctx, q, func(in modelInput) error {
		v, plan, err := a.modelPlan(ctx, in)
		if err != nil {
			return err
		}
		return apply(v, plan)
	})
}

// 只有预览、交付和新决定依赖当下设置。原回执的接收方只能取自当时的决定。
func (a *App) modelPlan(ctx context.Context, in modelInput) (ModelPreview, policy.ModelPlan, error) {
	recipient, err := a.resolveModel(true, true)
	if err != nil {
		return ModelPreview{}, policy.ModelPlan{}, modelError(err)
	}
	request := in.request(recipient)
	request.Available = a.responseAvailable
	v := ModelPreview{Head: in.status.Head, Simulation: recipient.Mode == "", Recipient: recipient, Template: request.Template, Fields: request.Fields, selection: in.selection}
	plan, err := request.Plan()
	if err != nil {
		return ModelPreview{}, policy.ModelPlan{}, chatError(err)
	}
	if a.protocol() || a.sampleFields(in.fields) {
		if err := a.checkModelHistory(ctx, plan.Evidence(), recipient); err != nil {
			return ModelPreview{}, policy.ModelPlan{}, err
		}
		prior, err := request.Previous(ctx, a.data)
		if err != nil {
			return ModelPreview{}, policy.ModelPlan{}, modelError(err)
		}
		v.Offline, v.Existing, v.Pending, v.Retry = a.service == nil, prior.Job, prior.Pending, prior.Retry
	}
	v.Scope = plan.Digest()
	v.Recorded = in.status.RecordedSimulation(v.Scope)
	v.head, v.scope = v.Head, v.Scope
	return v, plan, nil
}

// 在同一份固定原件上按原顺序取出选择项。队列执行时传签收时的选项，不能再次读取全局默认。
func (in modelInput) request(r model.Recipient) model.Request {
	q := model.Request{Recipient: r, Proof: in.proof, Template: distill.WordTemplate()}
	if r.Mode != "" {
		q.Template = distill.WordObjectTemplate()
	}
	for i, f := range in.fields {
		q.Fields = append(q.Fields, policy.Fragment{Ref: "s" + strconv.Itoa(i+1), Field: f.Kind, Text: f.Text})
	}
	return q
}
