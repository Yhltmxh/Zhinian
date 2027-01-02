package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"strings"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/ime"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// DictionaryQuestion 明确发起一次本机查询。新输入与引用本会话的意图任务互斥。
type DictionaryQuestion struct {
	// Previous 仅在继续补充当前临时修改时指定上次本机查询号。
	Previous string `json:"previous,omitzero"`
	// Selected 在对话里只接受本次查找列出的候选之一。
	Selected string `json:"selected,omitzero"`
	// After 只在明确按本会话刚保存的待办核对当前行时给出。
	After string `json:"after,omitzero"`
	// Session 不能从当前页面或上次查询推断。
	Session string `json:"session"`
	// Intake 为本次接收许可。
	Intake string `json:"intake"`
	// Text 用户本次输入，不写入任务、消息或日志。
	Text string `json:"text,omitzero"`
	// Mode 可指定 query 或 edit。original 只与澄清任务号一起使用，在本机重读原句。
	Mode string `json:"mode,omitzero"`
	// Hint 为本人点击核对的意图任务号。缺省按原建议核对，澄清不会自动转为操作。
	Hint string `json:"hint,omitzero"`
	// Focus 仅限刚查过、与本会话及当前版本绑定的对象引用。
	Focus string `json:"focus,omitzero"`
}

// DictionaryCounts 词条按当前保存版计数，候选只计来源仍可核实的原结果。
type DictionaryCounts struct {
	// Words 选用的个人词数。
	Words int `json:"words"`
	// Phrases 选用的快捷短语数。
	Phrases int `json:"phrases"`
	// ExcludedWords 排除的个人词数。
	ExcludedWords int `json:"excludedWords"`
	// ExcludedPhrases 排除的快捷短语数。
	ExcludedPhrases int `json:"excludedPhrases"`
	// Pending 仍待审阅。
	Pending int `json:"pending"`
	// Held 原决定为暂缓。
	Held int `json:"held"`
	// Rejected 原决定为拒绝。
	Rejected int `json:"rejected"`
	// Adopted 已有落稳的版本采用。
	Adopted int `json:"adopted"`
}

// DictionaryEntry 对应当前整版中的一条稳定记录。
type DictionaryEntry struct {
	// Row 保留选用状态和原行号。
	ime.Row
	// Ref 提供本会话下一次显式选择的依据。
	Ref string `json:"ref"`
	// Trace 仅在原件和原建议仍可核实时展示。
	Trace *IMETrace `json:"trace,omitzero"`
}

// DictionaryCandidate 只显示原批的事实，不从当前重码推断用户当时的理由。
type DictionaryCandidate struct {
	// Review 仅用于明确处理当前建议，不能加入手填草稿或直接保存。
	Review string `json:"review,omitzero"`
	// IMECandidate 与词表页采用同一状态和校验结果，不带草稿票。
	IMECandidate
	// Ref 绑定原批、顺序、决定修订和当前读权。
	Ref string `json:"ref"`
	// Batch 为本批固定编号。
	Batch string `json:"batch"`
	// Item 原批次一开始的项号。
	Item int `json:"item"`
	// Against 原批保存时可核实的比较版本。零表示未核实。
	Against uint64 `json:"against"`
	// Mode 区分手工选取、两种离线样本与正式建议。
	Mode string `json:"mode"`
}

// DictionaryView 在当前读权范围内返回本机事实，不含修改、保存或导出许可。
type DictionaryView struct {
	// Proposal 仅在对话查改时返回限时差异，未确认时不产生待办或词典版本。
	Proposal *DictionaryEdit `json:"proposal,omitzero"`
	// Change 只为首次核对回显本句提出的值。重读时只剩动作和类型。
	Change chat.Change `json:"change,omitzero"`
	// Head 是读取时的权限依据。
	Head policy.Head `json:"head"`
	// Session 是本次查询的会话号。
	Session string `json:"session"`
	// Intake 仅供当前临时查询核对有效期。
	Intake string `json:"intake"`
	// Action 说明本次已识别的操作。
	Action string `json:"action"`
	// Status 区分未建、不可读、失效、无匹配和等待澄清。
	Status string `json:"status"`
	// Version 只取当前保存版，不能回退到旧版。
	Version uint64 `json:"version"`
	// Counts 在当前版或来源不可读时不提供。
	Counts *DictionaryCounts `json:"counts,omitzero"`
	// Partial 为真表示候选仅有可核实部分，不能据此推断总数。
	Partial bool `json:"partial"`
	// Entries 返回符合本次条件的词条，不向模型传送。
	Entries []DictionaryEntry `json:"entries"`
	// Candidates 只列可核实的原建议。
	Candidates []DictionaryCandidate `json:"candidates"`
	// Conflicts 按本版中的行序对应 Entries。
	Conflicts []ime.Notice `json:"conflicts"`
	// From 本次明确选择的比较起点。
	From uint64 `json:"from,omitzero"`
	// To 本次明确选择的比较终点。
	To uint64 `json:"to,omitzero"`
	// Difference 两版选用行的实际差异。
	Difference *ime.Difference `json:"difference,omitzero"`
	// LastExport 为独立目标的最近成功版本，不能据此宣称已经部署。
	LastExport uint64 `json:"lastExport,omitzero"`
	// ExportJob 只引用成功回执，不含路径。
	ExportJob string `json:"exportJob,omitzero"`
	// ExportStatus 区分未选目录、未导出、已记录与待核对。
	ExportStatus string `json:"exportStatus,omitzero"`
	// Check 为本次可见快照提供短期只读核对，不能用来修改或选择其他内容。
	Check string `json:"check"`
	plan  dictionaryPlan
}

type dictionaryPlan struct {
	after                              string
	redacted                           bool
	original                           bool
	session, intake, read, focus, hint string
	op                                 chat.Operation
}

// DictionaryAccess 在传入查询前限定本次接收的主体和范围。
type DictionaryAccess struct {
	// Session 绑定只在本机核对的会话。
	Session string `json:"session"`
	// Head 限定允许接收查询时看到的权限。
	Head policy.Head `json:"head"`
}

// AllowDictionaryInput 只在本进程接收一条查询。不得替代问答、待办或词表保存授权。
func (a *App) AllowDictionaryInput(ctx context.Context, c DictionaryAccess) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.canChat(); err != nil {
		return "", err
	}
	s, e := a.policy.Status()
	if e != nil {
		return "", permissionError(e)
	}
	if !s.ChatIn(c.Session, a.mode()) {
		return "", ErrDenied
	}
	id, err := a.policy.AllowLookup(ctx, c.Head, c.Session)
	return id, permissionError(err)
}

func (a *App) beginLookup(ctx context.Context, session, intake string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := a.canChat(); err != nil {
		return err
	}
	return permissionError(a.policy.CheckLookup(session, intake, true))
}

// QueryDictionary 不读取模型设置，也不会调用模型或改动词典。对外交付前须 ConfirmDelivery。
func (a *App) QueryDictionary(ctx context.Context, q DictionaryQuestion) (DictionaryView, error) {
	return a.ReceiveDictionary(ctx, q.Session, q.Intake, func() (DictionaryQuestion, error) { return q, nil })
}

// ReceiveDictionary 读取正文前消费本次许可。只在本机解释一句话，交付前须 ConfirmDelivery。
func (a *App) ReceiveDictionary(ctx context.Context, id, intake string, read func() (DictionaryQuestion, error)) (DictionaryView, error) {
	if err := a.beginLookup(ctx, id, intake); err != nil {
		return DictionaryView{}, err
	}
	q, err := read()
	if err != nil {
		return DictionaryView{}, err
	}
	maintenance := q.Mode == "maintenance"
	if q.Previous != "" && (!maintenance || !digestID.MatchString(q.Previous) || q.Hint != "") || q.Selected != "" && (!maintenance || !digestID.MatchString(q.Selected)) {
		return DictionaryView{}, ErrInvalid
	}
	original := q.Mode == "original"
	if q.Session != id || q.Intake != intake || q.Focus != "" && !digestID.MatchString(q.Focus) {
		return DictionaryView{}, ErrInvalid
	}
	if original && q.Hint == "" || q.Hint != "" && (q.Text != "" || q.Mode != "" && !original && !maintenance) {
		return DictionaryView{}, ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s, err := a.policy.Status()
	if err != nil {
		return DictionaryView{}, permissionError(err)
	}
	p := dictionaryPlan{session: id, intake: intake, read: a.chatSession(s, id).Read, focus: q.Focus, hint: q.Hint, original: original}
	if p.read == "" {
		return DictionaryView{}, ErrDenied
	}
	if q.Hint != "" {
		p.op, err = a.checkedHint(ctx, p, q.Hint)
	} else if maintenance {
		p.op, err = chat.Maintenance(q.Text)
		if q.Previous != "" {
			old := a.maintenance[id]
			if old.intake != q.Previous || a.policy.CheckLookup(id, q.Previous, false) != nil {
				return DictionaryView{}, ErrConflict
			}
			if change, ok := chat.CompleteCode(q.Text, old.command.Change); ok {
				if old.command.Target != q.Focus {
					return DictionaryView{}, ErrConflict
				}
				action := "add"
				if change.Action == "code" {
					action = "focus"
				}
				p.op = chat.Operation{Action: action, Change: change}
			}
		}
	} else {
		p.op, err = chat.Recognize(q.Text, q.Mode)
	}
	if err != nil {
		return DictionaryView{}, ErrInvalid
	}
	p.after = q.After
	if p.after != "" && (!digestID.MatchString(p.after) || p.op.Action != "summary" || p.hint != "") {
		return DictionaryView{}, ErrInvalid
	}
	// 页面只能预判原句可能有指代。本机判定还需澄清时丢弃引用，不据此查询或预填。
	if p.op.Action == "clarify" && (p.hint == "" || p.original) {
		p.focus = ""
	}
	if maintenance && p.op.Action != "focus" {
		p.focus = ""
	}
	if p.op.Action != "focus" && p.focus != "" {
		return DictionaryView{}, ErrInvalid
	}
	if p.op.Term != "" {
		p.op.Term = a.queryTerm(p, p.op.Term)
	}
	v, err := a.dictionaryView(ctx, p)
	if err != nil || !maintenance {
		return v, err
	}
	return a.offerMaintenance(ctx, v, q.Selected)
}

func (a *App) checkedHint(ctx context.Context, p dictionaryPlan, job string) (chat.Operation, error) {
	if !digestID.MatchString(job) {
		return chat.Operation{}, ErrInvalid
	}
	r, err := a.readChatJob(job)
	if err != nil || r.Recipient.Mode != a.mode() || r.Session != p.session || r.Step != policy.Understand || r.Job.State != "completed" {
		return chat.Operation{}, ErrDenied
	}
	t, err := a.openTurn(ctx, r, p.read)
	if err != nil {
		return chat.Operation{}, err
	}
	if policy.DictionaryTools(r.IntentTemplate) {
		if p.original {
			return chat.Operation{}, ErrInvalid
		}
		op, err := chat.VerifyTool(t.Question, t.Answer)
		if op.Action == "focus" && p.focus != r.Subject {
			return chat.Operation{}, ErrConflict
		}
		return op, err
	}
	h, err := r.intent(t)
	if err != nil {
		return chat.Operation{}, ErrInvalid
	}
	// 原句与澄清必须来自同一轮，重读时也按当前许可复核。已有建议仍走确认理解的入口。
	if p.original {
		if h.Action != "clarify" {
			return chat.Operation{}, ErrInvalid
		}
		return chat.Recognize(t.Question, "")
	}
	if h.Action == "code" {
		return chat.Operation{Action: "focus", Change: chat.Change{Action: "code", Kind: "phrase", Code: h.Value}}, nil
	}
	if h.Action == "find" || h.Action == "summary" {
		return chat.Operation{Action: h.Action, Term: h.Value}, nil
	}
	return chat.Operation{Action: "clarify"}, nil
}

// 引用不含查词条件。切换会话、重启、撤权重授或修订推进后不能借用。
func (a *App) dictionaryRef(p dictionaryPlan, base IMERef, object any) string {
	mac := hmac.New(sha256.New, []byte(a.imeRowKey))
	raw, err := json.Marshal([]any{"dictionary-focus-v1", p.session, p.read, base, object})
	if err != nil {
		return ""
	}
	_, _ = mac.Write(raw)
	return hex.EncodeToString(mac.Sum(nil))
}

func (a *App) queryTerm(p dictionaryPlan, term string) string {
	return a.dictionaryRef(p, IMERef{}, []string{"lookup", p.intake, strings.ToLower(term)})
}
func (a *App) matchesTerm(p dictionaryPlan, text, code string) bool {
	return p.op.Term == a.queryTerm(p, text) || code != "" && (p.op.Term == a.queryTerm(p, code) || p.op.Term == a.queryTerm(p, strings.ReplaceAll(code, " ", "")))
}

func (a *App) inspectDictionary(ctx context.Context, p dictionaryPlan, proof *imeProof) (DictionaryView, error) {
	if err := a.canChat(); err != nil {
		return DictionaryView{}, err
	}
	if err := a.policy.CheckLookup(p.session, p.intake, false); err != nil {
		return DictionaryView{}, permissionError(err)
	}
	b, err := a.imeBook(ctx)
	if err != nil {
		return DictionaryView{}, err
	}
	b.proof = proof
	if p.read == "" || a.chatSession(b.status, p.session).Read != p.read {
		return DictionaryView{}, ErrDenied
	}
	op := p.op
	if p.hint != "" {
		from, err := a.checkedHint(ctx, p, p.hint)
		if err != nil {
			return DictionaryView{}, err
		}
		if from.Term != "" {
			from.Term = a.queryTerm(p, from.Term)
		}
		if p.redacted {
			from.Change.Text, from.Change.Code = "", ""
		}
		if op != from {
			return DictionaryView{}, ErrConflict
		}
	}
	v := DictionaryView{Head: b.status.Head, Session: p.session, Intake: p.intake, Version: b.revision(), Action: op.Action, Status: "ok", plan: p}
	if op.Action == "clarify" || op.Action == "focus" && p.focus == "" {
		v.Status = "clarify"
		return v, nil
	}
	if op.Action == "compare" {
		v.From, v.To = op.From, op.To
		if op.From > v.Version || op.To > v.Version {
			v.Status = "missing_version"
			return v, nil
		}
		compare := IMECompare{From: b.ref(op.From), To: b.ref(op.To), Revision: v.Version}
		if compare.From.Read == "" || compare.To.Read == "" {
			v.Status = "unreadable"
			return v, nil
		}
		result, e := a.compareIME(ctx, compare, b.proof)
		if e != nil {
			return dictionaryUnavailable(v, e)
		}
		v.Difference = &result.Changes
		return v, a.confirmProof(ctx, b)
	}
	if op.Action == "summary" || op.Action == "exports" || op.Action == "export" {
		if err = a.exportFacts(ctx, &v); err != nil {
			return DictionaryView{}, err
		}
		if op.Action == "exports" {
			return v, nil
		}
	}
	base := b.ref(v.Version)
	if v.Version == 0 {
		v.Status = "absent"
	} else if base.Read == "" {
		v.Status = "unreadable"
		return v, nil
	}
	var opened IMEOpened
	if v.Version > 0 {
		opened, err = a.openIME(ctx, b, base)
		if err != nil {
			return dictionaryUnavailable(v, err)
		}
	}
	after := ""
	if p.after != "" {
		after, err = a.afterRow(ctx, b, p)
		if err != nil {
			return DictionaryView{}, err
		}
	}
	v.Counts = &DictionaryCounts{}
	for i, row := range opened.Rows {
		switch {
		case row.Kind == "word" && row.Selected:
			v.Counts.Words++
		case row.Kind == "word":
			v.Counts.ExcludedWords++
		case row.Selected:
			v.Counts.Phrases++
		default:
			v.Counts.ExcludedPhrases++
		}
		if after == row.ID || op.Action == "focus" && p.focus == a.dictionaryRef(p, base, row.ID) || op.Action == "entries" || op.Action == "conflicts" || op.Action == "find" && a.matchesTerm(p, row.Text, row.Code) {
			e := DictionaryEntry{Row: row, Ref: a.dictionaryRef(p, base, opened.Rows[i].ID)}
			for n := range opened.Traces {
				if opened.Traces[n].Row == row.ID {
					e.Trace = &opened.Traces[n]
					break
				}
			}
			v.Entries = append(v.Entries, e)
		}
	}
	if op.Action == "conflicts" {
		v.Conflicts = opened.Notices
	}
	if op.Action == "focus" && len(v.Entries) == 1 {
		return v, a.confirmProof(ctx, b)
	}
	switch op.Action {
	case "summary", "find", "candidates", "conflicts", "held", "rejected", "pending", "focus":
		if err = a.candidateFacts(ctx, b, &v); err != nil {
			return DictionaryView{}, err
		}
	}
	if op.Action == "focus" && len(v.Candidates) != 1 {
		return DictionaryView{}, ErrConflict
	}
	if op.Action == "find" && len(v.Entries)+len(v.Candidates) == 0 && v.Status == "ok" {
		if v.Partial {
			v.Status = "partial"
		} else {
			v.Status = "no_match"
		}
	}
	if err = a.confirmProof(ctx, b); err != nil {
		return DictionaryView{}, err
	}
	return v, nil
}

func dictionaryUnavailable(v DictionaryView, err error) (DictionaryView, error) {
	if errors.Is(err, ErrDenied) || errors.Is(err, ErrDirectory) || errors.Is(err, ErrConflict) {
		v.Status = "restricted"
		return v, nil
	}
	return DictionaryView{}, err
}

// 只核对目标编号和历史成功回执。不扫描部署目录，也不补写导出状态。
func (a *App) exportFacts(ctx context.Context, v *DictionaryView) error {
	target, d := a.imeDestination()
	if target == nil {
		v.ExportStatus = "unavailable"
		return nil
	}
	b, h, err := a.readIMELedger(ctx)
	if err != nil {
		return err
	}
	defer b.proof.close()
	point := h.at(d.ID, "")
	v.ExportStatus = "none"
	if point.last != nil {
		v.LastExport = point.last.approval.Version
		v.ExportJob = point.latest()
		v.ExportStatus = "recorded"
	}
	if point.review || point.pending {
		v.ExportStatus = "review"
	}
	return nil
}
