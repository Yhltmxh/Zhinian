package app

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/ime"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// MaxIMEBytes 是一次词表输入的完整 JSON 字节上限。
const MaxIMEBytes = 1 << 20

// IMEPreview 是一次接收的内存结果，不代表已保存或可写入文件。
type IMEPreview struct {
	// Version 是本次预览的预期新版本号。
	Version uint64 `json:"version"`
	// Grant 对应用户发出本批前核对的单次许可。
	Grant string `json:"grant"`
	// Expires 为原接收许可过期时间，UTC。
	Expires time.Time `json:"expires"`
	// Result 只包含本批诊断和按勾选生成的文本。
	ime.Result
}

type imeSelection struct {
	prepare IMEPrepare
	head    policy.Head
	grant   string
	timer   *time.Timer
	// until 取自权限层实际消费的截止时刻，提交前仍须按时钟复核。
	until time.Time
	// rows 仅在整批通过校验后保留，内容不与调用者共享。
	rows []ime.Row
}

// PrepareIME 核实起始修订和读权，记录本机用户对本批的接收决定。原键不重开已用窗口。
func (a *App) PrepareIME(ctx context.Context, cmd IMEPrepare) (policy.Receipt, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	b, err := a.imeBook(ctx)
	if err != nil {
		return policy.Receipt{}, err
	}
	if a.upload.cancel != nil {
		return policy.Receipt{}, ErrUploadBusy
	}
	if cmd.Base != b.revision() {
		return policy.Receipt{}, ErrConflict
	}
	if cmd.Base == 0 && cmd.Read != "" || cmd.Base > 0 && !b.readable(IMERef{Version: cmd.Base, Read: cmd.Read}) {
		return policy.Receipt{}, ErrDenied
	}
	r, fresh, err := a.prepareIntake(ctx, cmd.Decision, "ime", "personal")
	if err != nil {
		return policy.Receipt{}, err
	}
	if !fresh {
		if a.imeDraft == nil || a.imeDraft.grant != r.ID || r.Revoked {
			return policy.Receipt{}, ErrExpired
		}
		if a.imeDraft.prepare != cmd {
			return policy.Receipt{}, ErrConflict
		}
		return r, nil
	}
	a.dropIME()
	d := &imeSelection{prepare: cmd, head: policy.Head{Identity: cmd.ExpectedIdentity, Revision: r.Revision}, grant: r.ID}
	a.imeDraft = d
	d.timer = time.AfterFunc(15*time.Minute, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.imeDraft == d {
			a.dropIME()
		}
	})
	return r, nil
}

// 由持 a.mu 的撤销、停服、替换或到期处理释放。旧计时器不能清除下一批。
func (a *App) dropIME() {
	if d := a.imeDraft; d != nil {
		if a.upload.grant == d.grant && a.upload.cancel != nil {
			a.upload.cancel()
		}
		d.timer.Stop()
		a.imeDraft = nil
		a.policy.EndSelection(d.grant)
	}
}

// 任何新决定都使本次核对失效，包括撤销后重授。接管前、解析后和交付前共用。
func (a *App) checkIMEIntake(grant string) error {
	d := a.imeDraft
	if d == nil || grant != d.grant {
		return ErrDenied
	}
	h, err := a.policy.Head()
	if err != nil {
		return permissionError(err)
	}
	if d.head != h {
		return ErrDenied
	}
	return nil
}

// PreviewIME 在读入 JSON 前消费许可，输入出错需重新授权。阻塞的输入须可并发关闭，
// 正常结束由调用者关闭。仅在内存处理，移交页面前须调用 ConfirmDelivery。
func (a *App) PreviewIME(ctx context.Context, grant string, source io.Reader) (IMEPreview, error) {
	if source == nil {
		return IMEPreview{}, ErrInvalid
	}
	readCtx, until, err := a.beginIntake(ctx, grant, "ime", "personal", 20*time.Second)
	if err != nil {
		return IMEPreview{}, err
	}
	stop := interruptRead(readCtx, source)
	rows, err := readIMERows(source)
	stop()
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.finishUpload(readCtx, grant, err); err != nil {
		a.dropIME()
		return IMEPreview{}, err
	}
	if err := a.checkIMEIntake(grant); err != nil {
		return IMEPreview{}, err
	}
	b, err := a.imeBook(ctx)
	if err != nil {
		return IMEPreview{}, err
	}
	d := a.imeDraft
	original, err := a.editSource(ctx, b, d.prepare)
	if err != nil {
		return IMEPreview{}, err
	}
	version := b.revision() + 1
	view := IMEPreview{Grant: grant, Expires: until.UTC(), Version: version, Result: ime.Preview(version, rows)}
	if len(view.Errors) == 0 {
		// 页面给出的新增编号只在草稿内有效。只有获准起点中同类型的原行可以继承历史编号。
		known := make(map[string]string, len(original))
		for _, row := range original {
			known[row.ID] = row.Kind
		}
		for i, row := range rows {
			if known[row.ID] != "" {
				if known[row.ID] != row.Kind {
					return IMEPreview{}, ErrInvalid
				}
			} else {
				rows[i].ID = checksum([]byte(grant + "\x00" + row.ID))[:32]
			}
		}
		d.rows, d.until = rows, until
	}
	return view, nil
}

// 在线路边界区分缺项、null 和明确排除。未知字段、重名键、无效 UTF-8 和尾随数据均拒绝。
func readIMERows(source io.Reader) ([]ime.Row, error) {
	raw, err := io.ReadAll(io.LimitReader(source, MaxIMEBytes+1))
	if len(raw) > MaxIMEBytes {
		return nil, ErrUploadLimit
	}
	if err != nil {
		return nil, ErrInvalid
	}
	// 在绑定切片前核实 rows 的元素数。正文只有外层对象、数组和单行对象三层。
	d := jsontext.NewDecoder(bytes.NewReader(raw))
	for {
		if _, err := d.ReadToken(); err == io.EOF {
			break
		} else if err != nil {
			return nil, ErrInvalid
		}
		if d.StackDepth() > 3 {
			return nil, ErrInvalid
		}
		if d.StackDepth() >= 2 {
			if kind, count := d.StackIndex(2); kind == '[' && count > ime.MaxRows {
				return nil, ErrUploadLimit
			}
		}
	}
	var body struct {
		// Rows 必须是数组，顺序与工作台完整草稿一致。
		Rows []struct {
			// ID 为草稿中的稳定行号。
			ID *string `json:"id"`
			// Kind 由用户选择的表决定。
			Kind *string `json:"kind"`
			// Text 不裁剪，保留空串以便定位到行。
			Text *string `json:"text"`
			// Code 同样由词表规则按行诊断。
			Code *string `json:"code"`
			// Selected 必须显式给出，false 仅表示排除。
			Selected *bool `json:"selected"`
		} `json:"rows"`
	}
	if json.Unmarshal(raw, &body, json.RejectUnknownMembers(true)) != nil || body.Rows == nil {
		return nil, ErrInvalid
	}
	rows := make([]ime.Row, len(body.Rows))
	for i, r := range body.Rows {
		if r.ID == nil || r.Kind == nil || r.Text == nil || r.Code == nil || r.Selected == nil {
			return nil, ErrInvalid
		}
		rows[i] = ime.Row{ID: *r.ID, Kind: *r.Kind, Text: *r.Text, Code: *r.Code, Selected: *r.Selected}
	}
	return rows, nil
}
