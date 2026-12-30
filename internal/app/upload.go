package app

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/archive"
	"github.com/Yhltmxh/Zhinian/internal/chatgpt"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// MaxUploadBytes 让传输入口在接收前拒绝已明确超限的上传。实际字节数仍由解析器核实。
const MaxUploadBytes = chatgpt.MaxUpload

// ErrUploadBusy 表示已有导出正在接收，或可同时保留的临时导出清单已满。
var ErrUploadBusy = errors.New("请等上传结束或撤销暂时不用的预检")

// ErrUploadLimit 表示这次导出或所选记录过大，未登记保存许可。
var ErrUploadLimit = errors.New("导出文件或所选内容超过限制")

// ErrUploadFormat 表示上传未收全或结构无法核对，不包含原文件信息。
var ErrUploadFormat = errors.New("无法识别完整的导出，请核对文件")

type activeUpload struct {
	grant  string
	cancel context.CancelFunc
}

// UploadCommand 只允许在指定的 ChatGPT 集合中临时接收一份导出，不授权永久保存。
type UploadCommand struct {
	// Decision 绑定接收决定时的本机策略。
	Decision
	// Collection 由用户选择的本机编号。
	Collection int `json:"collection"`
}

// UploadTicket 是一次上传的准确范围。原始路径和文件名不交给后台。
type UploadTicket struct {
	// Grant 是已获准的临时接收许可。
	Grant string `json:"grant"`
	// Collection 必须与原接收决定一致。
	Collection int `json:"collection"`
}

// PrepareUpload 在读取文件前独立登记一次短期接收决定。
func (a *App) PrepareUpload(ctx context.Context, cmd UploadCommand) (policy.Receipt, error) {
	collection, err := archive.ChatGPTCollection(cmd.Collection)
	if err != nil {
		return policy.Receipt{}, ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	r, _, err := a.prepareIntake(ctx, cmd.Decision, "chatgpt", collection)
	return r, err
}

// 持 a.mu 调用。手填词表和文件上传共用一次接收决定，来源与集合由入口固定。
func (a *App) prepareIntake(ctx context.Context, cmd Decision, source, collection string) (policy.Receipt, bool, error) {
	if !commandKey.MatchString(cmd.RequestKey) || !digestID.MatchString(cmd.ExpectedIdentity) {
		return policy.Receipt{}, false, ErrInvalid
	}
	if a.stopped {
		return policy.Receipt{}, false, ErrStopped
	}
	if a.backup != "" {
		return policy.Receipt{}, false, ErrBackingUp
	}
	c := cmd.command(policy.Collect)
	c.Source, c.Collection = source, collection
	r, fresh, err := a.policy.Decide(ctx, c)
	return r, fresh, permissionError(err)
}

// 只串行化领取和交付，解析时不占用任务锁或权限锁，允许用户立即撤销。
func (a *App) beginUpload(ctx context.Context, ticket UploadTicket) (context.Context, time.Time, error) {
	collection, err := archive.ChatGPTCollection(ticket.Collection)
	if err != nil {
		return nil, time.Time{}, ErrInvalid
	}
	return a.beginIntake(ctx, ticket.Grant, "chatgpt", collection, chatgpt.InspectTimeout)
}

// 各入口共用唯一一个在途读取，确保撤销和停服能找到准确的中断对象。
func (a *App) beginIntake(ctx context.Context, grant, source, collection string, timeout time.Duration) (context.Context, time.Time, error) {
	if !grantName.MatchString(grant) {
		return nil, time.Time{}, ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return nil, time.Time{}, ErrStopped
	}
	if a.backup != "" {
		return nil, time.Time{}, ErrBackingUp
	}
	if source == "ime" {
		if err := a.checkIMEIntake(grant); err != nil {
			return nil, time.Time{}, err
		}
	}
	count := 0
	for _, p := range a.previews {
		if p.view.Collection != 0 {
			count++
		}
	}
	if a.upload.cancel != nil || source == "chatgpt" && count >= 2 {
		return nil, time.Time{}, ErrUploadBusy
	}
	unlock, err := a.policy.Acquire(ctx, policy.Access{Action: policy.Collect, Grant: grant, Source: source, Collection: collection})
	if err != nil {
		return nil, time.Time{}, permissionError(err)
	}
	unlock()
	until, err := a.policy.Selection(grant)
	if err != nil {
		a.policy.EndSelection(grant)
		return nil, time.Time{}, permissionError(err)
	}
	readCtx, cancel := context.WithDeadline(ctx, minTime(until, time.Now().Add(timeout)))
	a.upload = activeUpload{grant: grant, cancel: cancel}
	return readCtx, until, nil
}

func minTime(left, right time.Time) time.Time {
	if left.Before(right) {
		return left
	}
	return right
}

// InspectUpload 只消费一次接收许可，取消或超时时中断读取，不返回部分结果。
// 可能阻塞的输入须实现允许并发中断的 io.Closer。正常结束由调用者关闭，不获准时不触碰输入。
func (a *App) InspectUpload(ctx context.Context, ticket UploadTicket, source io.Reader) (Preview, error) {
	if source == nil {
		return Preview{}, ErrInvalid
	}
	ctx, until, err := a.beginUpload(ctx, ticket)
	if err != nil {
		return Preview{}, err
	}
	stop := interruptRead(ctx, source)
	parsed, err := chatgpt.Inspect(ctx, source, ticket.Collection)
	stop()
	var p *selection
	if err == nil {
		p = newSelection(ticket.Grant, until, nil)
		// 同批无键副本无法判定是多个会话还是包装重复。先统计，再决定可选范围，
		// 不为第一条留下可以绕过页面直接签收的编号。
		copies := make(map[archive.Ref]int)
		for _, record := range parsed.Inputs {
			if record.Key == "" {
				copies[record.Ref]++
			}
		}
		for _, record := range parsed.Inputs {
			if err = ctx.Err(); err != nil {
				break
			}
			if record.Key == "" && copies[record.Ref] > 1 {
				p.view.Ambiguous++
				continue
			}
			p.add(record.Input, record.Ref, record.Bytes)
		}
	}
	if err == nil {
		p.view.Collection = ticket.Collection
		p.view.Invalid += parsed.Invalid
		p.view.Unrecognized, p.view.Unmatched = parsed.Unrecognized, parsed.Unmatched
		p.view.Unsupported, p.view.Ignored = parsed.Unsupported, parsed.Ignored
		err = a.annotateUpload(ctx, p)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	err = a.finishUpload(ctx, ticket.Grant, err)
	if err != nil {
		a.policy.EndSelection(ticket.Grant)
		return Preview{}, err
	}
	a.keep(p)
	return p.copy(), nil
}

// 仅据已完成的任务回执提示重导，不为预检另行读取已归档的正文。
func (a *App) annotateUpload(ctx context.Context, p *selection) error {
	index, isolated, err := a.archiveIndex(ctx)
	if err != nil {
		return err
	}
	known := make(map[string]bool, len(index))
	for _, entry := range index {
		known[entry.ref.Scope()] = true
	}
	p.view.Limit, p.view.Isolated = importLimit, isolated
	for i := range p.view.Options {
		if err := ctx.Err(); err != nil {
			return err
		}
		opt := &p.view.Options[i]
		in := p.input[opt.ID]
		opt.Created, opt.Project, opt.Location = in.Created, in.ProjectName, in.Location
		if b := in.Branch; b != nil {
			opt.Branch = "selected"
			if b.Tip == "" {
				opt.Branch = "unknown"
			}
		}
		opt.Snapshot = in.Key == ""
		opt.Known = known[opt.ID]
	}
	return nil
}

// 等待中断回调退出再交还输入，避免操作下一次请求。
func interruptRead(ctx context.Context, source io.Reader) func() {
	closer, ok := source.(io.Closer)
	if !ok {
		return func() {}
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		// 中断失败也不能交出清单，调用方的传输截止时间负责最终收尾。
		_ = closer.Close()
		close(done)
	})
	return func() {
		if !stop() {
			<-done
		}
	}
}

// 调用方持有 a.mu。交出预览之前必须复核仍然有效，失败信息不得夹带文件细节。
func (a *App) finishUpload(ctx context.Context, id string, err error) error {
	defer a.upload.cancel()
	a.upload = activeUpload{}
	switch {
	case a.stopped:
		return ErrStopped
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, ErrStorage):
		return ErrStorage
	case errors.Is(err, ErrInvalid):
		return ErrInvalid
	case errors.Is(err, chatgpt.ErrLimit), errors.Is(err, ErrUploadLimit):
		return ErrUploadLimit
	case err != nil:
		return ErrUploadFormat
	}
	if _, err := a.policy.Selection(id); err != nil {
		return permissionError(err)
	}
	return nil
}

// UploadPreview 仅查询本次尚未失效的临时清单，不能重新读取文件。
func (a *App) UploadPreview(ctx context.Context, ticket UploadTicket) (Preview, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return Preview{}, ErrStopped
	}
	if err := ctx.Err(); err != nil {
		return Preview{}, err
	}
	if a.upload.grant == ticket.Grant && a.upload.cancel != nil {
		return Preview{}, ErrUploadBusy
	}
	p, err := a.selection(ticket.Grant)
	if err != nil {
		return Preview{}, err
	}
	if ticket.Collection == 0 || p.view.Collection != ticket.Collection {
		return Preview{}, ErrInvalid
	}
	return p.copy(), nil
}
