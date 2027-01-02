package distill

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

const objectStep = "dictionary-v2"

// WordAttempt 在相同选材和设置下区分原任务与另批的尝试。同一任务重开仍得到同一批次。
type WordAttempt struct {
	// Live 区分正式请求与本机合成试用，保存时还须与原暂存许可逐项匹配。
	Live bool
	// Result 是请求查重键，仍由模型入口核实。
	Result string
	// Job 是原签收号，一个词条任务只能派发一次。
	Job string
}

// Mode 固定结果读写许可所属的集合。已保存的试用结果继续使用原集合。
func (a WordAttempt) Mode() string {
	if a.Live {
		return "live"
	}
	return "offline"
}

func (a WordAttempt) key() string {
	if !fingerprint.MatchString(a.Result) || !fingerprint.MatchString(a.Job) {
		return ""
	}
	if a.Live {
		return hash("live-words-v2\x00", []byte(a.Result+a.Job))
	}
	return hash("isolated-words-v2\x00", []byte(a.Result+a.Job))
}

// ExtractWordObject 只核验第二版模板的唯一对象，不能降回旧样本或猜测字段。
// 暂存依据只在持有原件的这一次交接内使用，不能单凭解析成功提交结果。
func ExtractWordObject(fields []WordInput, raw []byte, attempt WordAttempt, stage policy.Staged) (WordBatch, error) {
	var reply struct {
		// Candidates 必须是显式数组。空数组表示确实没有建议。
		Candidates jsontext.Value `json:"candidates"`
	}
	key := attempt.key()
	if len(raw) > 64<<10 || key == "" || json.Unmarshal(raw, &reply, json.RejectUnknownMembers(true)) != nil || reply.Candidates.Kind() != '[' {
		return WordBatch{}, ErrWords
	}
	b, err := ExtractWords(fields, nil, reply.Candidates)
	if err != nil {
		return WordBatch{}, err
	}
	b.Key = key
	b.result.Mode, b.result.Key, b.result.Step = attempt.Mode(), b.Key, objectStep
	b.result.Answer = hash("", raw)
	b.stage, b.attempt = stage, attempt
	for _, f := range fields {
		b.origins = append(b.origins, policy.Origin(f.Field, f.Text, f.Evidence))
	}
	data, err := json.Marshal(b.result)
	if err != nil {
		return WordBatch{}, ErrWords
	}
	b.record = hash("word-result\x00", data)
	return b, nil
}

// WordObjectRef 只定位已核验的一批建议，供核对保存进度和申请阅读。没有候选或暂存依据。
func WordObjectRef(attempt WordAttempt, record string) (WordBatch, error) {
	k := attempt.key()
	if k == "" || !fingerprint.MatchString(record) {
		return WordBatch{}, ErrWords
	}
	return WordBatch{Key: k, record: record, result: wordResult{Key: k, Step: objectStep, Mode: attempt.Mode()}}, nil
}

// PublishedObject 仅供清理暂存和查重时核实同一批结果是否正式发布。未曾批准保存、快照不全或
// 摘要不符时一律保留现场，不能把同名入口当作发布回执，也不能据此回填正文。
func (b WordBatch) PublishedObject(d *local.Data, status policy.Status) bool {
	if _, known := status.ResultStore(b.result.Mode, b.record); !known || b.result.Step != objectStep || b.Key != b.result.Key {
		return false
	}
	saved, err := b.Saved(d)
	if err != nil || !saved {
		return false
	}
	snap, err := d.ReadSnapshot("results", "word-"+b.Key)
	return err == nil && snap.Revision == 1 && hash("word-result\x00", snap.Body) == b.record
}

// OpenObject 在原结果读权下重开已经保存的整批建议。
// 调用方固定原件并核对所有字段许可，此处再核对原尝试摘要、证据顺序及每项出处。
func (b WordBatch) OpenObject(ctx context.Context, d *local.Data, p *policy.Policy, read string, fields []WordInput, answer string) (WordBatch, error) {
	if !p.BoundTo(d) || b.result.Step != objectStep || b.Key != b.result.Key || !fingerprint.MatchString(answer) {
		return WordBatch{}, policy.ErrDenied
	}
	release, err := p.Acquire(ctx, policy.Access{Action: policy.Read, Source: "ime-result", Collection: b.result.Mode, Record: b.record, Grant: read})
	if err != nil {
		return WordBatch{}, err
	}
	snap, err := d.ReadSnapshot("results", "word-"+b.Key)
	release()
	var v wordResult
	if err != nil || snap.Revision != 1 || hash("word-result\x00", snap.Body) != b.record ||
		json.Unmarshal(snap.Body, &v, json.RejectUnknownMembers(true)) != nil || v.Mode != b.result.Mode || v.Step != objectStep || v.Key != b.Key || v.Answer != answer || v.Pick != nil ||
		len(fields) != len(v.Evidence) || !validWords(fields, v.Items) {
		return WordBatch{}, local.ErrDamaged
	}
	for i, f := range fields {
		if f.Evidence != v.Evidence[i] {
			return WordBatch{}, ErrWords
		}
	}
	b.result, b.Items = v, v.Items
	raw, err := b.body()
	if err != nil || !bytes.Equal(raw, snap.Body) {
		return WordBatch{}, local.ErrDamaged
	}
	if err = ctx.Err(); err != nil {
		return WordBatch{}, err
	}
	return b, nil
}
