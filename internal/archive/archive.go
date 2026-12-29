package archive

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"regexp"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ErrUnverified 表示证据、私有记录或资料库不可核实。不能按未导入重写。
var ErrUnverified = errors.New("原文或归档记录需要核对")

// ErrConflict 表示首份归档未完成或目标被改动，保留双方供核对。
var ErrConflict = errors.New("资料库已有其他版本，未替换原文")

// ErrPending 表示当前内容未取得完整的发布与归档回执。
var ErrPending = errors.New("原文尚未完成归档")

// Archive 负责已准许的原文及其阅读版，实例中与其他模块共用权限入口。
type Archive struct {
	data   *local.Data
	policy *policy.Policy
}

// New 绑定已独占的数据根，不创建资料库、不授予权限。
func New(data *local.Data, p *policy.Policy) *Archive { return &Archive{data: data, policy: p} }

// SaveRequest 由任务提供已签收的内容与当时冻结的保存范围。
type SaveRequest struct {
	// Input 只含选定的一条会话。
	Input Input
	// Grant 必须是允许永久保存该版本的决定。
	Grant string
	// Root 是签收时冻结的目标库身份。
	Root string
}

// Result 表示已完成文件发布和证据映射的单项结果。
type Result struct {
	// Ref 指向最终持久化的原文版本。
	Ref Ref
	// Reused 为真表示其他决定已经完成同一内容，本次不写副本。
	Reused bool
}

// Original 是获得阅读许可后的导入证据。不得将当前磁盘文本冒充历史原话。
type Original struct {
	// Ref 标识此时正在阅读的确定版本。
	Ref Ref `json:"ref"`
	// Input 是独立的原始消息副本。
	Input Input `json:"input"`
	// Path 是资料库内的相对路径，不能当成打开任意文件的参数。
	Path string `json:"path"`
	// Relation 是首份、可确认的追加或先后待核对的并列版本。
	Relation string `json:"relation"`
	// Marks 按消息序号给出同一版本内的证据标识，不包含其他版本的正文出处。
	Marks []Mark `json:"marks"`
}

// Mark 定位当时的消息版本与它相对比照版的变化。
type Mark struct {
	// Version 与消息序号和分支无关。
	Version string `json:"version"`
	// Change 在首份记录中为 original，此后按同键消息比较。
	Change string `json:"change"`
}

type evidence struct {
	// Schema 限定原文证据格式。未知版本保留原记录。
	Schema int `json:"schema"`
	// Ref 必须与 Input 重新计算的会话 ID 和版本都一致。
	Ref Ref `json:"ref"`
	// Input 保存当初获准的原话，不因外部修改或重导而变动。
	Input Input `json:"input"`
	// Delta 仅后续版本需要，固定比照版本、消息次序和原话出处。
	Delta *delta `json:"delta,omitzero"`
	// Write 在证据首次落盘时固定，与可核对的单文件操作一一对应。
	Write local.SourceWrite `json:"write"`
	// File 仅在本机已复读发布后的文件并记录回执后填写。
	File local.Baseline `json:"file"`
	// CompletedBy 记录实际完成映射的决定，使丢响应重试仍能区分本次成功和原样复用。
	CompletedBy string `json:"completedBy"`
}

var grantID = regexp.MustCompile(`^G[a-f0-9]{64}$`)
var hashID = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (r Ref) store(grant, location string) policy.Access {
	return policy.Access{Action: policy.Store, Source: r.Source, Collection: r.Collection, Record: r.StoreScope(location), Grant: grant}
}

// 防止把在另一根装配的策略或提交锁用于本地文件。未核实前不访问任何证据。
func (a *Archive) acquire(ctx context.Context, access policy.Access) (func(), error) {
	if !a.policy.BoundTo(a.data) {
		return nil, ErrUnverified
	}
	return a.policy.Acquire(ctx, access)
}

// 首个原文文件按会话固定操作号。丢失会话映射时仍能查到旧的写入意图。
func (r Ref) operation() string { return "O" + fingerprint([]byte("first-source\x00"+r.ID)) }

func (r Ref) path() string { return r.Source + "/" + r.ID + "/对话.md" }

func (e evidence) body() []byte {
	return readingCopy(e.Input, e.Ref, e.Schema, e.Delta)
}

func (a *Archive) persist(e evidence, prior uint64) error {
	b, err := json.Marshal(e.compact())
	if err != nil {
		return ErrUnverified
	}
	if _, err := a.data.SaveSnapshot("archive", e.Ref.slot(e.Delta != nil), prior, b); err != nil {
		return ErrUnverified
	}
	return nil
}

// Target 验证该版本的存储许可后，按需创建并锁定默认资料库，返回供签收冻结的身份。
func (a *Archive) Target(ctx context.Context, grant string, in Input) (string, error) {
	ref, err := Identify(in)
	if err != nil {
		return "", err
	}
	unlock, err := a.acquire(ctx, ref.store(grant, in.Location))
	if err != nil {
		return "", err
	}
	defer unlock()
	s, err := a.data.OpenSources("", true)
	if err != nil {
		return "", ErrUnverified
	}
	return s.Identity(), nil
}

// 续办不得按已移动、重建或重新选择的库解释旧许可。
func (a *Archive) destination(root string) (*local.Sources, error) {
	s, err := a.data.OpenSources("", false)
	if err != nil {
		return nil, ErrUnverified
	}
	if s.Identity() != root {
		return nil, ErrConflict
	}
	return s, nil
}

// reserve 把选定证据和操作号一起保存。半完成项只能用第一次接收的原话和定位生成阅读版。
func (a *Archive) reserve(ctx context.Context, r SaveRequest, ref Ref) (evidence, error) {
	unlock, err := a.acquire(ctx, ref.store(r.Grant, r.Input.Location))
	if err != nil {
		return evidence{}, err
	}
	defer unlock()
	if _, err := a.destination(r.Root); err != nil {
		return evidence{}, err
	}
	e, err := a.load(ctx, ref)
	if errors.Is(err, ErrPending) {
		plan, planErr := a.history(ctx, r, ref)
		if planErr != nil {
			return evidence{}, planErr
		}
		e = evidence{Schema: currentSchema, Ref: ref, Input: r.Input, Delta: plan, Write: ref.write(r.Root, plan != nil)}
		if !a.data.UnusedWrite(e.Write.Operation) || !e.Delta.valid(ref, r.Input, false) {
			return evidence{}, ErrUnverified
		}
		if err := ctx.Err(); err != nil {
			return evidence{}, err
		}
		if plan != nil {
			// 直接出处可能已在上次保存之后损坏。先按新清单完整复原，再登记本版证据。
			if _, err := a.restore(ctx, e.compact()); err != nil {
				return evidence{}, err
			}
		}
		err = a.persist(e, 0)
	}
	if err == nil && e.Write.Root != r.Root {
		return evidence{}, ErrConflict
	}
	if err == nil && e.CompletedBy == "" {
		// 另一批可能先于原任务恢复。即使本次有新许可，也只按已登记的决定补映射。
		err = a.recordPublished(ctx, &e, e.body())
	}
	return e, err
}

func fileError(err error) error {
	if errors.Is(err, local.ErrSourceConflict) {
		return ErrConflict
	}
	return ErrUnverified
}

// Save 在任务持有当前项的提交权时调用。证据先落盘，只恢复未完成的原文，不覆盖已有文件。
// 成功后用原决定重交返回原结果，用新的决定原样重导标为复用。外部删除不触发补写。
func (a *Archive) Save(ctx context.Context, req SaveRequest) (Result, error) {
	ref, err := Identify(req.Input)
	if err != nil {
		return Result{}, err
	}
	e, err := a.reserve(ctx, req, ref)
	if err != nil {
		return Result{}, err
	}
	if e.CompletedBy != "" {
		return Result{Ref: ref, Reused: e.CompletedBy != req.Grant}, nil
	}
	body := e.body()
	want := ref.store(req.Grant, req.Input.Location)
	if err := a.stage(ctx, e, want, body); err != nil {
		return Result{}, err
	}
	return a.publish(ctx, e, want, body)
}

// 暂存和发布分开判权，撤销可在两步之间生效。每一步在复核后的短锁内操作单个目标。
func (a *Archive) stage(ctx context.Context, e evidence, want policy.Access, body []byte) error {
	unlock, err := a.acquire(ctx, want)
	if err != nil {
		return err
	}
	defer unlock()
	s, err := a.destination(e.Write.Root)
	if err != nil {
		return err
	}
	if err := s.StageNew(e.Write, body); err != nil {
		return fileError(err)
	}
	return nil
}

// 最后重读意图归属和证据版本。文件回执先落盘，即使映射更新失败也只能补记不能重写。
func (a *Archive) publish(ctx context.Context, e evidence, want policy.Access, body []byte) (Result, error) {
	unlock, err := a.acquire(ctx, want)
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	current, err := a.load(ctx, e.Ref)
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	if err != nil || current.Write != e.Write || current.Input.Location != e.Input.Location || !bytes.Equal(current.body(), body) {
		return Result{}, ErrUnverified
	}
	if current.CompletedBy != "" {
		return Result{Ref: e.Ref, Reused: current.CompletedBy != want.Grant}, nil
	}
	s, err := a.destination(e.Write.Root)
	if err != nil {
		return Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if err := a.beginReadings(ctx, s); err != nil {
		return Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	_, err = s.PublishNew(e.Write, body, want.Grant)
	if err != nil {
		return Result{}, fileError(err)
	}
	if err := a.recordPublished(ctx, &current, body); err != nil || current.CompletedBy == "" {
		return Result{}, ErrUnverified
	}
	return Result{Ref: e.Ref, Reused: current.CompletedBy != want.Grant}, nil
}

// 每次查清单或取全文都在当前读权内核对精确版本，不修改任何文件。
func (a *Archive) readable(ctx context.Context, ref Ref) (evidence, error) {
	unlock, err := a.acquire(ctx, policy.Access{Action: policy.Read, Source: ref.Source, Collection: ref.Collection, Record: ref.Scope()})
	if err != nil {
		return evidence{}, err
	}
	defer unlock()
	e, err := a.load(ctx, ref)
	if err != nil {
		return evidence{}, err
	}
	if e.CompletedBy == "" {
		return evidence{}, ErrPending
	}
	return e, nil
}

func (e evidence) relation() string {
	if e.Delta == nil {
		return "initial"
	}
	return e.Delta.Relation
}

// Description 是一次获准阅读后可展示的清单信息，不持有原话。
type Description struct {
	// Title 是本次导出使用的标题。
	Title string
	// Messages 计入所有可见路径的消息。
	Messages int
	// Relation 与对应详情一致。
	Relation string
	basis    Ref
}

// ComparedID 仅从调用方本次已核实可读的清单中取比照编号。
func (d Description) ComparedID(readable map[Ref]string) string {
	return readable[d.basis]
}

// Describe 核对与读取原话相同的证据，只保留本次列清单需要的字段。
func (a *Archive) Describe(ctx context.Context, ref Ref) (Description, error) {
	e, err := a.readable(ctx, ref)
	if err != nil {
		return Description{}, err
	}
	d := Description{Title: e.Input.Title, Messages: len(e.Input.Messages), Relation: e.relation()}
	if e.Delta != nil {
		d.basis = ref
		d.basis.Version = e.Delta.Basis
	}
	return d, nil
}

// Read 在核对当前读权后取得指定原文和逐条证据，不交出其他视图的标识。
func (a *Archive) Read(ctx context.Context, ref Ref) (Original, error) {
	e, err := a.readable(ctx, ref)
	if err != nil {
		return Original{}, err
	}
	result := Original{Ref: ref, Input: e.Input, Path: e.Write.Path, Relation: e.relation(), Marks: make([]Mark, len(e.Input.Messages))}
	for i, m := range e.Input.Messages {
		if e.Delta == nil {
			result.Marks[i] = Mark{Version: messageVersion(ref.ID, m), Change: "original"}
		} else {
			part := e.Delta.Order[i]
			result.Marks[i] = Mark{Version: part.Version, Change: part.Change}
		}
	}
	return result, nil
}
