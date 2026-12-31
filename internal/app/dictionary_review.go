package app

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"encoding/json/v2"
	"strings"
)

// DictionaryReview 是本机用户对一条建议的新决定，不能替代采用和词表保存。
type DictionaryReview struct {
	// Session 限定当前可读会话。
	Session string `json:"session"`
	// Review 为本次核对过的原候选依据，不接收额外出处或正文。
	Review string `json:"review"`
	// RequestKey 用于同键查回。
	RequestKey string `json:"requestKey"`
	// Choice 允许暂缓、拒绝或明确恢复。
	Choice string `json:"choice"`
}

// DictionaryReviewed 用新引用重新核对同一项。修改它仍须用户明确确认。
type DictionaryReviewed struct {
	// IMEReviewed 与词表页共享同一审阅记录。
	IMEReviewed
	// Ref 绑定已签收的候选修订。重启或原查询过期时为空，需要重新查询。
	Ref string `json:"ref"`
}

type reviewScope struct {
	// Read 是原会话阅读许可。
	Read string `json:"read"`
	// Intake 约束本页查询有效期。
	Intake string `json:"intake"`
	// Origin 只绑定原结果、来源与候选修订。与手填草稿凭据分开签发。
	Origin  imeSuggestion `json:"origin"`
	session string
	hash    string
}

func (a *App) reviewToken(p dictionaryPlan, q imeSuggestion) string {
	scope := reviewScope{Intake: p.intake, Read: p.read, Origin: q}
	raw, e := json.Marshal(scope)
	if e != nil || len(raw) > 15<<10 {
		return ""
	}
	return a.dictionaryRef(p, q.Against, scope) + "." + base64.RawURLEncoding.EncodeToString(raw)
}

func (a *App) reviewScope(id, token string) (reviewScope, error) {
	_, body, ok := strings.Cut(token, ".")
	if !digestID.MatchString(id) || !ok || len(token) > 21<<10 {
		return reviewScope{}, ErrInvalid
	}
	var scope reviewScope
	data, err := base64.RawURLEncoding.Strict().DecodeString(body)
	if err != nil || json.Unmarshal(data, &scope, json.RejectUnknownMembers(true)) != nil {
		return reviewScope{}, ErrInvalid
	}
	p := dictionaryPlan{session: id, intake: scope.Intake, read: scope.Read}
	if !hmac.Equal([]byte(token), []byte(a.reviewToken(p, scope.Origin))) {
		return reviewScope{}, ErrDenied
	}
	scope.session = id
	return scope, nil
}

func (a *App) checkReviewScope(b imeBook, s reviewScope) error {
	if err := a.canChat(); err != nil {
		return err
	}
	if err := a.policy.CheckLookup(s.session, s.Intake, false); err != nil {
		return permissionError(err)
	}
	if a.chatSession(b.status, s.session).Read != s.Read || b.ref(b.revision()) != s.Origin.Against {
		return ErrConflict
	}
	return nil
}

// ReviewDictionary 重读原件，按同一批次修订签收决定。重复提交只按现有读权查账，重启或过期后仅返回原回执。
func (a *App) ReviewDictionary(ctx context.Context, c DictionaryReview) (DictionaryReviewed, error) {
	if !commandKey.MatchString(c.RequestKey) || !digestID.MatchString(c.Session) || len(c.Review) > 21<<10 || reviewState(c.Choice) == "" {
		return DictionaryReviewed{}, ErrInvalid
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return DictionaryReviewed{}, ErrInvalid
	}
	hash := checksum(raw)
	prior, err := a.reviewReceipt(ctx, c, hash)
	if prior.RequestKey != "" || err != nil {
		return prior, err
	}
	scope, err := a.reviewScope(c.Session, c.Review)
	if err != nil {
		return DictionaryReviewed{}, err
	}
	scope.hash = hash
	q := scope.Origin
	r, err := a.reviewIME(ctx, IMEReview{IMEInput: q.IMEInput, ID: q.ID, Read: q.Read, Store: q.Store, Item: q.Item, Revision: q.Revision, Choice: c.Choice, RequestKey: c.RequestKey}, &scope)
	if err != nil {
		return DictionaryReviewed{}, err
	}
	return a.reviewed(scope, r), nil
}

func (a *App) reviewed(scope reviewScope, r IMEReviewed) DictionaryReviewed {
	q := scope.Origin
	ref := a.candidateRef(dictionaryPlan{session: scope.session, read: scope.Read}, q.Against, IMECandidates{IMEInput: q.IMEInput, ID: q.ID, Read: q.Read, Store: q.Store, Revision: r.Revision}, q.Item)
	return DictionaryReviewed{IMEReviewed: r, Ref: ref}
}

// 查账先核原请求摘要与当前读权。查询到期或重启后只能取回决定号，不再派生可操作引用。
func (a *App) reviewReceipt(ctx context.Context, c DictionaryReview, hash string) (DictionaryReviewed, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.canChat(); err != nil {
		return DictionaryReviewed{}, err
	}
	b, err := a.imeBook(ctx)
	if err != nil {
		return DictionaryReviewed{}, err
	}
	defer b.proof.close()
	if a.chatSession(b.status, c.Session).Read == "" {
		return DictionaryReviewed{}, ErrDenied
	}
	events, err := a.reviewLog()
	if err != nil {
		return DictionaryReviewed{}, err
	}
	for _, e := range events {
		if e.RequestKey != c.RequestKey {
			continue
		}
		if hash != e.Hash {
			return DictionaryReviewed{}, ErrConflict
		}
		if e.Result == "" || b.status.ReadGrant("ime-result", e.Mode, e.Result) == "" {
			return DictionaryReviewed{}, ErrDenied
		}
		s, err := a.reviewScope(c.Session, c.Review)
		if err == nil && a.checkReviewScope(b, s) == nil {
			return a.reviewed(s, e.IMEReviewed), nil
		}
		return DictionaryReviewed{IMEReviewed: e.IMEReviewed}, nil
	}
	return DictionaryReviewed{}, nil
}
