package app

import (
	"context"
	"slices"

	"github.com/Yhltmxh/Zhinian/internal/distill"
	"github.com/Yhltmxh/Zhinian/internal/ime"
	"github.com/Yhltmxh/Zhinian/internal/library"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// IMEInput 限定一份可复核的笔记输入，不接受页面填写的原文或回答。
type IMEInput struct {
	// Selection 在本地挑词时只有该项，模型建议则含本次使用的全部字段。
	Selection IMEMaterials `json:"selection"`
	// Mode 用 local 表示本地挑选，sample 和 offline 标明试用，live 标明正式建议。
	Mode string `json:"mode"`
	// Task 为 offline 和 live 派发所需的原任务号，不代替来源或结果读权。
	Task string `json:"task,omitzero"`
	// Pick 仅在本地挑词时提交一个按原文定位的片段。
	Pick *distill.WordPick `json:"pick,omitzero"`
}

// IMECandidateQuery 只核对候选和已有词表，不保存任何条目或决定。
type IMECandidateQuery struct {
	// IMEInput 确定原建议的内容及来源限制。
	IMEInput
	// Against 明确当前版本。未获准阅读时 Read 留空，不能推断没有冲突。
	Against IMERef `json:"against"`
	// Codes 仅供手动补码或纠音时重新核对，按候选原序提供全部待核对的编码。
	Codes []string `json:"codes,omitzero"`
}

// IMERelation 只显示和该项有关的已获准条目。
type IMERelation struct {
	// Reason 沿用词表的重复、同音、异读和短码冲突原因。
	Reason string `json:"reason"`
	// Line 从 1 起，在候选或当前版本的完整清单内定位。
	Line int `json:"line"`
	// Candidate 为真时对应本批另一项，否则对应保存版。
	Candidate bool `json:"candidate"`
	// Text 只供侧边对照，不作为选择号。
	Text string `json:"text"`
	// Code 为参与本次比较的拼音或短码。
	Code string `json:"code"`
}

// IMECandidate 是待用户逐项核对的建议，不带预先选用的状态。
type IMECandidate struct {
	// Field 对应本批第几个获准字段，从 1 起。
	Field int `json:"field"`
	// Source 是该项的完整出处，不能用其他字段补上下文。
	Source string `json:"source"`
	// Kind 和手填类型一致。
	Kind string `json:"kind"`
	// Text 是逐字可追溯的片段或标签。
	Text string `json:"text"`
	// Original 保留初始建议的编码，未提供时为空。
	Original string `json:"original"`
	// Code 供当前审阅，空值表示待补全。
	Code string `json:"code"`
	// Polyphonic 提醒用户核对常见多音字，非完整字典。
	Polyphonic string `json:"polyphonic"`
	// State 表明待决定、暂缓、拒绝或已采用。加入页面草稿没有采用效力。
	State string `json:"state"`
	// Version 只在已采用时标明实际提交的版本。
	Version uint64 `json:"version,omitzero"`
	// 指示这一项最后变动的批次修订，其他项暂缓不撤销草稿里的本项。
	last uint64
	// Ticket 为本次启动中获准带入草稿的来源凭据，不是保存决定。缺码或重码时没有。
	Ticket string `json:"ticket,omitzero"`
	// Relations 只包括有权看到的本地对照和本批冲突。
	Relations []IMERelation `json:"relations"`
}

// IMECandidates 是按同次授权核对的待审列表。返回给页面前须 ConfirmDelivery。
type IMECandidates struct {
	// Head 涵盖目录、各字段用途和对照版权限。
	Head policy.Head `json:"head"`
	// ID 只定位同一次输入和处理步骤，不能凭此取得原文。
	ID string `json:"id"`
	// Against 说明核对时采用的版本号和读权。
	Against IMERef `json:"against"`
	// Compared 表示对照版确实可读，或尚未保存第一版。
	Compared bool `json:"compared"`
	// IMEInput 回显本次选择和片段，不能将同名词的其他出处误认为当前选择。
	IMEInput
	// Interrupted 表示曾批准保存但未找到已提交快照，单独批准恢复前不交付候选。
	Interrupted bool `json:"interrupted"`
	// StagedUntil 非零表示本机接收的回答仍在等待单独保存，只展示截止时刻，不交付候选。
	StagedUntil int64 `json:"stagedUntil,omitzero"`
	// Saved 表示这批结果已经单独保存，不代表可以阅读。
	Saved bool `json:"saved"`
	// Store 为当前可记录审阅决定的许可，空串时不能写决定。
	Store string `json:"store"`
	// Read 为本批当前阅读许可，空串时不能展示已存结果。
	Read string `json:"read"`
	// Revision 只随本批用户决定与实际采用而递增。
	Revision uint64 `json:"revision"`
	// Items 原序呈现。中断、协议回答尚未保存或已保存且未授权阅读时隐藏，获准后空数组表示没有建议。
	Items []IMECandidate `json:"items"`
	// 原始输入和修订只在本次交接内保留，不依赖可变的返回切片。
	query IMECandidateQuery
	head  policy.Head
}

// 独立试用实例的合成回答。直接演示只做本地校验，离线任务还须核对已落稳的本次回答。
const exampleAnswer = `[
 {"ref":"s1","kind":"word","text":"重庆银行","code":"chong qing yin hang"},
 {"ref":"s2","kind":"phrase","text":"PostgreSQL","code":"znpg"}
]`

func (a *App) sampleFields(fields []library.WordField) bool {
	return a.imeDemo && len(fields) == 2 && fields[0].Kind == "title" && fields[0].Text == "重庆银行接口联调" &&
		fields[1].Kind == "tag" && fields[1].Text == "PostgreSQL"
}

// 先验原建议，再验人工修订。不能靠改正一项掩盖原回答里混入的不合格条目。
func checkedWords(input []distill.WordInput, pick *distill.WordPick, raw []byte) (distill.WordBatch, error) {
	batch, err := distill.ExtractWords(input, pick, raw)
	if err != nil {
		return distill.WordBatch{}, ErrInvalid
	}
	if _, ok := ime.Review(nil, candidateRows(batch, nil)); !ok {
		return distill.WordBatch{}, ErrInvalid
	}
	return batch, nil
}

// 只把词条值交给纯计算模块。候选仍无实际行号、许可或采用状态。
func candidateRows(batch distill.WordBatch, codes []string) []ime.Row {
	rows := make([]ime.Row, len(batch.Items))
	for i, c := range batch.Items {
		rows[i] = ime.Row{Kind: c.Kind, Text: c.Text, Code: c.Code}
		if len(codes) > 0 {
			rows[i].Code = codes[i]
		}
	}
	return rows
}

func (q IMEInput) clone() IMEInput {
	q.Selection.Fields = slices.Clone(q.Selection.Fields)
	if q.Pick != nil {
		p := *q.Pick
		q.Pick = &p
	}
	return q
}

func (q IMEInput) modelResult() bool { return q.Mode == "offline" || q.Mode == "live" }

// 调用方持有原件，核对实际传入的每一项用途。材料不包含其他标题、标签或正文。
func (a *App) extractWords(ctx context.Context, s *library.WordSource, status policy.Status, q IMEInput) ([]library.WordField, distill.WordBatch, error) {
	empty := distill.WordBatch{}
	if len(q.Selection.Fields) == 0 || len(q.Selection.Fields) > 65 {
		return nil, empty, ErrInvalid
	}
	fields, err := q.Selection.selected(s.Fields(status))
	if err != nil {
		return nil, empty, err
	}
	if err := a.checkFields(ctx, s, status.Head, fields, true); err != nil {
		return nil, empty, err
	}
	if !q.modelResult() && q.Task != "" {
		return nil, empty, ErrInvalid
	}
	var raw []byte
	switch q.Mode {
	case "local":
		if q.Pick == nil || len(fields) != 1 {
			return nil, empty, ErrInvalid
		}
	case "offline", "live":
		if q.Pick != nil || !a.protocol() && !a.sampleFields(fields) {
			return nil, empty, ErrDenied
		}
		r, err := a.readModel(q.Task)
		if err != nil || r.Recipient.Mode != a.mode() || r.wordAttempt().Mode() != q.Mode || r.Job.State != "waiting_review" || r.Recipient.Stages() && r.Job.Cancelled {
			return nil, empty, ErrDenied
		}
		proof, err := s.ModelProof(fields)
		if err != nil {
			return nil, empty, permissionError(err)
		}
		batch, err := a.offlineWords(ctx, modelInput{selection: q.Selection, fields: fields, status: status, proof: proof}, r)
		return fields, batch, err
	case "sample":
		if !a.sampleFields(fields) {
			return nil, empty, ErrDenied
		}
		if q.Pick != nil {
			return nil, empty, ErrInvalid
		}
		raw = []byte(exampleAnswer)
	default:
		return nil, empty, ErrInvalid
	}
	input := make([]distill.WordInput, len(fields))
	for i, f := range fields {
		input[i] = distill.WordInput{Field: f.Kind, Text: f.Text, Evidence: s.Evidence(f.ID)}
	}
	batch, err := checkedWords(input, q.Pick, raw)
	return fields, batch, err
}

func reviewWords(batch distill.WordBatch, fields []library.WordField, before []ime.Row, codes []string) ([]IMECandidate, error) {
	if codes != nil && len(codes) != len(batch.Items) {
		return nil, ErrInvalid
	}
	rows := candidateRows(batch, codes)
	findings, ok := ime.Review(before, rows)
	if !ok {
		return nil, ErrInvalid
	}
	items := make([]IMECandidate, len(rows))
	for i, r := range rows {
		c := batch.Items[i]
		item := IMECandidate{Field: c.Field, Source: fields[c.Field-1].Text, Kind: c.Kind, Text: c.Text, Original: c.Code, Code: r.Code, Polyphonic: findings[i].Polyphonic}
		for _, n := range findings[i].Relations {
			which, line := before, n.Related
			if line > len(before) {
				which, line = rows, line-len(before)
			}
			other := which[line-1]
			item.Relations = append(item.Relations, IMERelation{Reason: n.Reason, Line: line, Candidate: n.Related > len(before), Text: other.Text, Code: other.Code})
		}
		items[i] = item
	}
	return items, nil
}

// IMECandidates 在当前修订上核实原件和候选。已失效的对照读权不能悄悄降为未对照。
// 只作本机预览，固定失败时由主库登记失联，不保存结果、版本或导出文件。
func (a *App) IMECandidates(ctx context.Context, q IMECandidateQuery) (IMECandidates, error) {
	return a.checkCandidates(ctx, q, nil)
}

// 重新交付时所有比较都要在本次原件保护释放之前完成。
func (a *App) checkCandidates(ctx context.Context, q IMECandidateQuery, previous *IMECandidates) (IMECandidates, error) {
	q.IMEInput = q.IMEInput.clone()
	q.Codes = slices.Clone(q.Codes)
	picked, err := a.pickBatch(ctx, q.IMEInput)
	if err != nil {
		return IMECandidates{}, err
	}
	s, batch, status, fields := picked.source, picked.batch, picked.status, picked.fields
	defer s.Close()
	// 先在任务锁外固定笔记、解释回答。随后与读版、保存共用任务锁，
	// 防止读取对照版到移交期间有新版插入。移交时还要复核持有的原件及每项用途。
	a.mu.Lock()
	defer a.mu.Unlock()
	b, err := a.imeBook(ctx)
	if err != nil {
		return IMECandidates{}, err
	}
	// 同一篇笔记也可能是对照版来源，整个交接只读一次。
	b.proof.notes[q.Selection.IMENote] = s
	defer func() {
		delete(b.proof.notes, q.Selection.IMENote)
		b.proof.close()
	}()
	if b.status.Head != status.Head || q.Against.Version != b.revision() {
		return IMECandidates{}, ErrConflict
	}
	var before []ime.Row
	if q.Against.Read != "" {
		v, err := a.openIME(ctx, b, q.Against)
		if err != nil {
			return IMECandidates{}, err
		}
		before = v.Rows
	}
	now := IMECandidates{Head: status.Head, head: status.Head, ID: batch.Key, Against: q.Against, Compared: q.Against.Read != "" || b.revision() == 0, IMEInput: q.IMEInput.clone(), query: q}
	if err = a.resultFor(ctx, &now, batch, status); err != nil {
		return IMECandidates{}, err
	}
	// 协议回答暂存只供恢复。正式保存和阅读获准之前连候选条数也不能交付。
	if a.protocol() && q.modelResult() && !now.Saved {
		task, err := a.readModel(q.Task)
		if err != nil || task.Job.Cancelled || task.Job.State != "waiting_review" || task.WordRecord != batch.Record() {
			return IMECandidates{}, ErrConflict
		}
		now.StagedUntil = b.status.ResponseDeadline(task.Job.Approval, task.Job.ID)
		if now.StagedUntil == 0 {
			return IMECandidates{}, ErrDenied
		}
	} else if !now.Interrupted && (!now.Saved || now.Read != "") {
		now.Items, err = reviewWords(batch, fields, before, q.Codes)
		if err != nil {
			return IMECandidates{}, err
		}
		var events []imeDecisionRecord
		if now.Saved {
			events, err = a.reviewLog()
			if err != nil {
				return IMECandidates{}, err
			}
		}
		if err = b.reviewState(&now, events); err != nil {
			return IMECandidates{}, err
		}
	}
	a.offerRows(&now)
	if previous != nil && !previous.matches(now) {
		return IMECandidates{}, ErrConflict
	}
	if err := a.confirmProof(ctx, b); err != nil {
		return IMECandidates{}, err
	}
	if err := a.checkFields(ctx, s, status.Head, fields, true); err != nil {
		return IMECandidates{}, err
	}
	return now, nil
}

// 移交前用原选择重算。只对照公开的结果，私有输入不会从这些结果中反推。
func (a *App) deliverCandidates(ctx context.Context, v IMECandidates) error {
	if v.Head != v.head || v.Head.Identity == "" {
		return ErrDenied
	}
	_, err := a.checkCandidates(ctx, v.query, &v)
	return err
}

func (v IMECandidates) matches(now IMECandidates) bool {
	if !v.IMEInput.same(now.IMEInput) || v.Interrupted != now.Interrupted || v.StagedUntil != now.StagedUntil || v.Saved != now.Saved || v.Store != now.Store || v.Read != now.Read || v.Revision != now.Revision {
		return false
	}
	return v.Head == now.Head && v.ID == now.ID && v.Against == now.Against && v.Compared == now.Compared && slices.EqualFunc(v.Items, now.Items, func(a, b IMECandidate) bool {
		return a.Ticket == b.Ticket && a.State == b.State && a.Version == b.Version && a.Field == b.Field && a.Source == b.Source && a.Kind == b.Kind && a.Text == b.Text && a.Original == b.Original && a.Code == b.Code && a.Polyphonic == b.Polyphonic && slices.Equal(a.Relations, b.Relations)
	})
}

func (q IMEInput) same(other IMEInput) bool {
	return q.Mode == other.Mode && q.Task == other.Task && q.Selection.IMENote == other.Selection.IMENote &&
		slices.Equal(q.Selection.Fields, other.Selection.Fields) &&
		(q.Pick == other.Pick || (q.Pick != nil && other.Pick != nil && *q.Pick == *other.Pick))
}
