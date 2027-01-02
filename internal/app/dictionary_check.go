package app

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"encoding/json/v2"
	"strings"

	"github.com/Yhltmxh/Zhinian/internal/chat"
)

// 即使页面已持有结果，仍须持续复核来源。凭据不带原句、词面、短码或结果明文。
type dictionaryCheck struct {
	// After 绑定原保存回执。
	After string `json:"after"`
	// Verb 与 Kind 约束本机后续可提出的修改种类，不保留用户输入的新值。
	Verb string `json:"verb"`
	// Kind 是明确指定的词条类型。
	Kind string `json:"kind"`
	// Hint 只记录需再次核实的意图任务。
	Hint string `json:"hint"`
	// Original 区分用户另选本机核对原句与确认建议。后续重读仍须按同一路径核对。
	Original bool `json:"original,omitzero"`
	// Intake 受本次临时许可、进程和到期时间约束。
	Intake string `json:"intake"`
	// Read 固定会话阅读许可。
	Read string `json:"read"`
	// Action 仅限原本机查询。
	Action string `json:"action"`
	// Match 是按本次接收号核对的条件摘要。
	Match string `json:"match"`
	// From 固定比较起点。
	From uint64 `json:"from"`
	// To 固定比较终点。
	To uint64 `json:"to"`
	// Focus 只用于本次会话确认过的对象。
	Focus string `json:"focus"`
	// Result 核对原视图，来源或审阅变化即失效。
	Result string `json:"result"`
}

func (a *App) dictionaryView(ctx context.Context, p dictionaryPlan) (DictionaryView, error) {
	proof := newIMEProof()
	defer proof.close()
	return a.dictionaryWithProof(ctx, p, proof)
}

func (a *App) dictionaryWithProof(ctx context.Context, p dictionaryPlan, proof *imeProof) (DictionaryView, error) {
	v, err := a.inspectDictionary(ctx, p, proof)
	if err != nil {
		return DictionaryView{}, err
	}
	c := dictionaryCheck{
		After: p.after, Verb: p.op.Change.Action, Kind: p.op.Change.Kind, Hint: p.hint, Original: p.original,
		Intake: p.intake, Read: p.read, Action: p.op.Action, Match: p.op.Term, From: p.op.From, To: p.op.To,
		Focus: p.focus, Result: a.dictionaryRef(p, IMERef{}, v),
	}
	raw, err := json.Marshal(c)
	if err != nil || c.Result == "" {
		return DictionaryView{}, ErrStorage
	}
	v.Check = a.dictionaryRef(p, IMERef{}, c) + "." + base64.RawURLEncoding.EncodeToString(raw)
	if v.Status == "ok" || v.Status == "absent" {
		v.Change = p.op.Change
	}
	return v, nil
}

// ReadDictionary 只读复核原查询。内容变化须重新查询，交付前仍须 ConfirmDelivery。
func (a *App) ReadDictionary(ctx context.Context, session, check string) (DictionaryView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	proof := newIMEProof()
	defer proof.close()
	v, err := a.recheckDictionary(ctx, session, check, proof)
	if err != nil {
		return DictionaryView{}, err
	}
	return a.attachMaintenance(ctx, v, proof)
}
func (a *App) recheckDictionary(ctx context.Context, session, check string, proof *imeProof) (DictionaryView, error) {
	sig, body, ok := strings.Cut(check, ".")
	if !ok || len(body) > 2048 || !digestID.MatchString(sig) || !digestID.MatchString(session) {
		return DictionaryView{}, ErrInvalid
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(body)
	var c dictionaryCheck
	if err != nil || json.Unmarshal(raw, &c, json.RejectUnknownMembers(true)) != nil {
		return DictionaryView{}, ErrInvalid
	}
	p := dictionaryPlan{
		after: c.After, redacted: true, session: session, hint: c.Hint, original: c.Original,
		read: c.Read, intake: c.Intake, focus: c.Focus,
		op: chat.Operation{Change: chat.Change{Action: c.Verb, Kind: c.Kind}, Action: c.Action, Term: c.Match, From: c.From, To: c.To},
	}
	if !hmac.Equal([]byte(sig), []byte(a.dictionaryRef(p, IMERef{}, c))) {
		return DictionaryView{}, ErrDenied
	}
	v, err := a.dictionaryWithProof(ctx, p, proof)
	if err != nil {
		return DictionaryView{}, err
	}
	if v.Check != check {
		return DictionaryView{}, ErrConflict
	}
	return v, nil
}
