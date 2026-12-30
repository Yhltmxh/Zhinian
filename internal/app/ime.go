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
	// Grant 对应用户发出本批前核对的单次许可。
	Grant string `json:"grant"`
	// Expires 为原接收许可过期时间，UTC。
	Expires time.Time `json:"expires"`
	// Result 只包含本批诊断和按勾选生成的文本。
	ime.Result
}

// PrepareIME 记录本机用户对本批的接收决定。原键重交不重开已用窗口。
func (a *App) PrepareIME(ctx context.Context, cmd Decision) (policy.Receipt, error) {
	return a.prepareIntake(ctx, cmd, "ime", "personal")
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
	var view IMEPreview
	if err == nil {
		view = IMEPreview{Grant: grant, Expires: until.UTC(), Result: ime.Preview(1, rows)}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.finishUpload(readCtx, grant, err); err != nil {
		a.policy.EndSelection(grant)
		return IMEPreview{}, err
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
