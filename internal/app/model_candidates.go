package app

import (
	"context"

	"github.com/Yhltmxh/Zhinian/internal/distill"
	"github.com/Yhltmxh/Zhinian/internal/model"
)

// ModelReview 用签收号接手一批已完成的建议，不从进度记录直接交付内容。
type ModelReview struct {
	// Job 是原模型任务号。
	Job string `json:"job"`
	// Against 固定用户当前核对的词典版本和读权。
	Against IMERef `json:"against"`
}

// ModelCandidates 按原始选择进入统一审阅流程。原件、用途或读权已失效时不交付。
// 和 IMECandidates 相同，移交前须 ConfirmDelivery。
func (a *App) ModelCandidates(ctx context.Context, q ModelReview) (IMECandidates, error) {
	if a.mode() == "local" {
		return IMECandidates{}, ErrDenied
	}
	r, err := a.readModel(q.Job)
	if err != nil {
		return IMECandidates{}, err
	}
	if r.Recipient.Mode != a.mode() || r.Job.State != "waiting_review" || r.Recipient.Stages() && r.Job.Cancelled {
		return IMECandidates{}, ErrConflict
	}
	return a.IMECandidates(ctx, IMECandidateQuery{Against: q.Against, IMEInput: IMEInput{Selection: r.Selection, Mode: r.wordAttempt().Mode(), Task: q.Job}})
}

// 首次完成、重新打开和保存前都使用这套核对。固定样本只按已收指纹找回，
// 不依据选中标题虚构回答，也不能将新模板、其他模型或另一版原件套入旧结果。
func (a *App) offlineWords(ctx context.Context, in modelInput, r modelRecord) (distill.WordBatch, error) {
	if r.Recipient.Mode != a.mode() {
		return distill.WordBatch{}, ErrDenied
	}
	if a.protocol() {
		return a.isolatedWords(ctx, in, r)
	}
	if !a.sampleFields(in.fields) {
		return distill.WordBatch{}, ErrDenied
	}
	q := in.request(r.Recipient)
	result, err := q.ResultKey()
	if err != nil || result != r.Result {
		return distill.WordBatch{}, ErrConflict
	}
	o, err := model.Lookup(a.data, r.Job.ID, r.Job.Approval, result)
	if err != nil {
		return distill.WordBatch{}, modelError(err)
	}
	content := a.offlineAnswer()
	if !o.Matches(content) {
		return distill.WordBatch{}, ErrConflict
	}
	plan, err := in.proof.Bind(q.Fields, q.Template, r.Recipient.Fingerprint())
	if err != nil {
		return distill.WordBatch{}, ErrDenied
	}
	evidence := plan.Evidence()
	input := make([]distill.WordInput, len(in.fields))
	for i, f := range in.fields {
		input[i] = distill.WordInput{Field: f.Kind, Text: f.Text, Evidence: evidence[i]}
	}
	b, err := checkedWords(input, nil, []byte(content))
	if err != nil {
		return distill.WordBatch{}, err
	}
	batch, err := b.Offline(result)
	if err != nil {
		return distill.WordBatch{}, ErrInvalid
	}
	return batch, nil
}
