package distill

import (
	"bytes"
	"context"
	"encoding/json/v2"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 只保留获准字段的证据摘要和核对过的原建议。人工编码、笔记路径和原始回答都不在这里。
type wordResult struct {
	// Step 区分本地提取、固定样本与第二版协议对象。
	Step string `json:"step"`
	// Answer 仅在第二版记录原尝试的回答摘要，用于重开后核对归属。
	Answer string `json:"answer,omitzero"`
	// Mode 区分本地挑词、固定样本、单次离线建议和正式建议。
	Mode string `json:"mode"`
	// Key 绑定本次输入及步骤。阅读许可还绑定整份结果。
	Key string `json:"key"`
	// Evidence 按输入顺序记录各个字段证据，来源限制涵盖全部输入。
	Evidence []string `json:"evidence"`
	// Pick 只有本地挑选时保留片段范围。
	Pick *WordPick `json:"pick,omitzero"`
	// Items 一次保存整批，不保存用户修订后的值。
	Items []WordCandidate `json:"items"`
}

// 按原始选区、全部字段证据和原建议固定许可所指的完整结果。
func freezeWords(key string, fields []WordInput, pick *WordPick, items []WordCandidate) (WordBatch, error) {
	result := wordResult{Step: "dictionary-v1", Mode: "sample", Key: key, Items: items}
	if pick != nil {
		value := *pick
		result.Pick = &value
		result.Mode = "local"
	}
	for _, f := range fields {
		result.Evidence = append(result.Evidence, f.Evidence)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return WordBatch{}, ErrWords
	}
	return WordBatch{Key: key, Items: items, result: result, record: hash("word-result\x00", raw)}, nil
}

// Record 绑定原建议和证据。不得交给页面充当阅读许可。
func (b WordBatch) Record() string { return b.record }

// Items 是交给应用的切片。调用方换入不同内容或改动其中一项都不能沿用原许可。
func (b WordBatch) body() ([]byte, error) {
	r := b.result
	r.Items = b.Items
	raw, err := json.Marshal(r)
	if err != nil || r.Key != b.Key || hash("word-result\x00", raw) != b.record {
		return nil, ErrWords
	}
	return raw, nil
}

// Saved 只按记录名查询是否有已发布的快照。不能据此显示结果或认定它完好。
func (b WordBatch) Saved(data *local.Data) (bool, error) {
	if b.Key != b.result.Key || b.record == "" {
		return false, ErrWords
	}
	name := "word-" + b.Key
	ids, err := data.SnapshotIDsWithPrefix("results", name)
	if err != nil || len(ids) > 1 || len(ids) == 1 && ids[0] != name {
		return false, local.ErrDamaged
	}
	return len(ids) == 1, nil
}

// Save 在应用完成词条校验后，只为这一批原建议新建一次快照。调用方持续固定原件，
// 此处在许可短锁内复核版本凭据。提交失败先查 Saved，不能覆盖或续写已有结果。
func (b WordBatch) Save(ctx context.Context, data *local.Data, p *policy.Policy, cmd policy.LocalCommand, grant string, proof interface{ Valid() bool }) error {
	if !p.BoundTo(data) {
		return policy.ErrDenied
	}
	raw, err := b.body()
	if err != nil || proof == nil || cmd.Source != "ime-result" || cmd.Collection != b.result.Mode || len(cmd.Records) != 1 || cmd.Records[0] != b.record {
		return ErrWords
	}
	if saved, err := b.Saved(data); err != nil || saved {
		return local.ErrDamaged
	}
	release, err := p.AcquireStore(ctx, grant, cmd)
	if err != nil {
		return err
	}
	defer release()
	if !proof.Valid() {
		return ErrWords
	}
	if b.result.Step == objectStep {
		if err := p.CheckWordAnswerLocked(ctx, b.stage, b.attempt.Job, b.attempt.Result, b.result.Answer, b.origins, b.attempt.Live); err != nil {
			return err
		}
	}
	if _, err := data.SaveSnapshot("results", "word-"+b.Key, 0, raw); err != nil {
		return local.ErrDamaged
	}
	return nil
}

// Verify 用当前有权阅读的结果逐字节核对本次重算。缺失、损坏或不一致时不能用新建议顶替。
// 原件和所有字段许可仍须由调用方在实际交接时复核。
func (b WordBatch) Verify(ctx context.Context, data *local.Data, p *policy.Policy, read string) error {
	if !p.BoundTo(data) {
		return policy.ErrDenied
	}
	raw, err := b.body()
	if err != nil {
		return err
	}
	release, err := p.Acquire(ctx, policy.Access{Action: policy.Read, Source: "ime-result", Collection: b.result.Mode, Record: b.record, Grant: read})
	if err != nil {
		return err
	}
	snap, err := data.ReadSnapshot("results", "word-"+b.Key)
	release()
	if err != nil || snap.Revision != 1 || !bytes.Equal(snap.Body, raw) {
		return local.ErrDamaged
	}
	return ctx.Err()
}

// Offline 将校验过的原建议与模型入口核实的实参、模板和策略绑定。
// 许可、任务号和文件位置不影响复用。直接固定样本和本地挑词不能替代这次结果。
func (b WordBatch) Offline(resultKey string) (WordBatch, error) {
	if _, err := b.body(); err != nil || b.result.Mode != "sample" || !fingerprint.MatchString(resultKey) {
		return WordBatch{}, ErrWords
	}
	b.Key = hash("offline-words-v1\x00", []byte(b.Key+resultKey))
	b.result.Mode, b.result.Key = "offline", b.Key
	raw, err := json.Marshal(b.result)
	if err != nil {
		return WordBatch{}, ErrWords
	}
	b.record = hash("word-result\x00", raw)
	return b, nil
}
