package chatgpt

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/archive"
)

// MaxUpload 是原始上传的最大字节数。
const MaxUpload = 32 << 20

// ErrLimit 表示输入超过本次受控的接收或解析容量。
var ErrLimit = errors.New("导出内容超出本次上限")

// ErrFormat 表示输入已损坏、未收全或不是可识别容器。
var ErrFormat = errors.New("无法核对导出结构或完整性")

// Report 是待用户选择的临时内容。只包含结构完整、来源可核实的原文，失败仅计数。
type Report struct {
	// Inputs 按输入顺序保留合格会话，由归档入口统一判重。
	Inputs []archive.Input
	// Invalid 计入已知结构中损坏的记录。
	Invalid int
	// Unrecognized 表示不属于已知会话结构的 JSON 记录数。
	Unrecognized int
	// Unmatched 是身份、父关系或路径无法核实的会话数。
	Unmatched int
	// Unsupported 是有附件或暂不支持的消息类型的会话数。
	Unsupported int
	// Ignored 是容器中跳过的非 JSON 文件数，不计入会话。
	Ignored int
}

// Inspect 只在已获准后读取当前输入，不返回任何未经核实的部分结果。
func Inspect(ctx context.Context, source io.Reader, number int) (Report, error) {
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	collection, err := archive.ChatGPTCollection(number)
	if err != nil || source == nil {
		return Report{}, ErrFormat
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	limited := &io.LimitedReader{R: checkedReader{ctx, source}, N: MaxUpload + 1}
	input := bufio.NewReader(limited)
	batch := inspection{ctx: ctx, collection: collection}
	prefix, err := input.Peek(4)
	if err != nil && err != io.EOF {
		if ctx.Err() != nil {
			return Report{}, ctx.Err()
		}
		return Report{}, ErrFormat
	}
	if isZip(prefix) {
		err = batch.readZIP(input)
	} else {
		err = batch.readJSON(input, 1)
	}
	switch {
	case ctx.Err() != nil:
		return Report{}, ctx.Err()
	case limited.N == 0 || errors.Is(err, ErrLimit):
		return Report{}, ErrLimit
	case err != nil || batch.records == 0:
		return Report{}, ErrFormat
	default:
		return batch.report, nil
	}
}

type checkedReader struct {
	ctx    context.Context
	source io.Reader
}

// Read 限制单次读取以便长输入能定期检查取消，底层负责中断已经阻塞的读取。
func (r checkedReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.source.Read(p[:min(len(p), 64<<10)])
}

type inspection struct {
	ctx        context.Context
	collection string
	records    int
	kept       int
	report     Report
}

// 仅从开头去掉一次 UTF-8 BOM，再略过 JSON 空白，不改变消息内的任何字节。
func firstByte(input *bufio.Reader) (byte, error) {
	b, err := input.Peek(3)
	if err != nil && err != io.EOF {
		return 0, err
	}
	// 只丢弃 Peek 已确认在缓冲区内的字节，不会触发新读取。
	if bytes.Equal(b, []byte{0xef, 0xbb, 0xbf}) {
		_, _ = input.Discard(3)
	}
	for {
		b, err := input.Peek(1)
		if err != nil {
			return 0, err
		}
		switch b[0] {
		case ' ', '\n', '\r', '\t':
			_, _ = input.Discard(1)
		default:
			return b[0], nil
		}
	}
}

func (batch *inspection) readJSON(input *bufio.Reader, entry int) error {
	first, err := firstByte(input)
	if err != nil || first != '{' && first != '[' {
		return ErrFormat
	}
	// 外层只划分记录。单条另用严格解码拒绝坏编码和重复键，不能用替换字符改写原话。
	d := jsontext.NewDecoder(input, jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	if first == '[' {
		if _, err := d.ReadToken(); err != nil {
			return ErrFormat
		}
	}
	for i := 1; first == '{' || d.PeekKind() != ']'; i++ {
		if err := batch.ctx.Err(); err != nil {
			return err
		}
		if batch.records >= 1000 {
			return ErrLimit
		}
		raw, err := d.ReadValue()
		if err != nil {
			return ErrFormat
		}
		if err := batch.add(raw, entry, i); err != nil {
			return err
		}
		if first == '{' {
			break
		}
	}
	if first == '[' {
		if _, err := d.ReadToken(); err != nil {
			return ErrFormat
		}
	}
	if _, err := d.ReadToken(); err != io.EOF {
		return ErrFormat
	}
	return nil
}

func (batch *inspection) add(raw jsontext.Value, entry, index int) error {
	if len(raw) > 4<<20 {
		return ErrLimit
	}
	// 先限定深度和令牌量，避免用很小的字节数构造巨大的空数组或节点映射。
	d := jsontext.NewDecoder(bytes.NewReader(raw), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	for tokens := 0; ; tokens++ {
		if _, err := d.ReadToken(); err == io.EOF {
			break
		} else if err != nil {
			return ErrFormat
		}
		if tokens >= 200000 || d.StackDepth() > 48 {
			return ErrLimit
		}
	}
	batch.records++
	value, why := decode(raw, batch.collection, fmt.Sprintf("条目 %d · 会话 %d", entry, index))
	switch why {
	case complete:
		batch.kept += len(raw)
		if batch.kept > MaxUpload {
			return ErrLimit
		}
		batch.report.Inputs = append(batch.report.Inputs, value)
	case invalid:
		batch.report.Invalid++
	case unmatched:
		batch.report.Unmatched++
	case unsupported:
		batch.report.Unsupported++
	default:
		batch.report.Unrecognized++
	}
	return nil
}
