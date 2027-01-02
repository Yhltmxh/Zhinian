package chat

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"os"
	"regexp"
	"strings"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

var digest = regexp.MustCompile("^[0-9a-f]{64}$")

// Record 只属于本次本机会话。首代固定输入，第二代至多追加一次经核实的回答。
type Record struct {
	// Session 绑定保存与读取许可，不能由路径推断。
	Session string `json:"session"`
	// Turn 与签收号一一对应。孤立的输入不能用于追问。
	Turn
}

// Save 按本次保存许可写入原问题或补齐旧演示回答。调用者串行化同一会话及其阅读许可。
// 重交完全相同的记录只核对，不能替换问题或覆盖回复。
func (r Record) Save(ctx context.Context, d *local.Data, p *policy.Policy, store string) error {
	return r.save(ctx, d, p, store, policy.Staged{})
}

// SaveStaged 在同会话首代输入后保存已校验的原回答。原尝试、回答字节与本地权利须在提交时仍相符。
func (r Record) SaveStaged(ctx context.Context, d *local.Data, p *policy.Policy, store string, stage policy.Staged) error {
	step := stage.Step()
	if template := stage.ToolTemplate(); template != "" {
		step = template
	}
	if !r.validAnswer(step) {
		return ErrInput
	}
	return r.save(ctx, d, p, store, stage)
}

// 业务校验与回执摘要缺一不可。提交和发布核对都按原用途解释，问答文本不当作指令。
func (r Record) validAnswer(step string) bool {
	if !textOK(r.Answer) {
		return false
	}
	switch step {
	case policy.Ask:
		return true
	case policy.ToolsV1, policy.ToolsV2:
		if step == policy.ToolsV2 {
			if _, ok := ToolExplanation(r.Answer); ok {
				return len(r.History) == 0
			}
		}
		_, err := VerifyTool(r.Question, r.Answer)
		return len(r.History) == 0 && err == nil
	case policy.Understand:
		_, err := VerifyObjectIntent(r.Question, r.Answer)
		return len(r.History) == 0 && err == nil
	default:
		return false
	}
}

func textDigest(value string) string {
	d := sha256.Sum256([]byte(value))
	return hex.EncodeToString(d[:])
}

func (r Record) save(ctx context.Context, d *local.Data, p *policy.Policy, store string, stage policy.Staged) error {
	if !p.BoundTo(d) || !digest.MatchString(r.Session) || !digest.MatchString(r.Job) || !textOK(r.Question) || r.Answer != "" && !textOK(r.Answer) {
		return ErrInput
	}
	release, err := p.Acquire(ctx, policy.Access{Action: policy.Store, Source: "chat", Collection: "offline", Record: r.Session, Grant: store})
	if err != nil {
		return err
	}
	defer release()
	raw, err := json.Marshal(r)
	if err != nil {
		return ErrInput
	}
	old, err := d.ReadSnapshot("chat", r.Job)
	if err == nil && bytes.Equal(old.Body, raw) {
		return nil
	}
	rev := uint64(0)
	if r.Answer == "" {
		if !errors.Is(err, os.ErrNotExist) {
			return policy.ErrConflict
		}
	} else {
		answer := textDigest(r.Answer)
		r.Answer = ""
		first, encode := json.Marshal(r)
		if err != nil || encode != nil || old.Revision != 1 || !bytes.Equal(first, old.Body) {
			return policy.ErrConflict
		}
		if err := p.CheckChatAnswerLocked(ctx, stage, r.Session, store, r.Job, textDigest(r.Question), answer); err != nil {
			return err
		}
		rev = 1
	}
	_, err = d.SaveSnapshot("chat", r.Job, rev, raw)
	return err
}

// Digest 固定签收时的问题和有序上文编号。签收、发布核对及授权读取沿用同一编码。
func (in Input) Digest() string {
	raw, err := json.Marshal(in)
	if err != nil {
		return ""
	}
	return textDigest(string(raw))
}

// AnswerDigest 只供核对原消息的发布情况。首代输入须与签收时一致，返回空摘要。
// 第二代只返回本机回答的摘要，调用者还须比对原尝试。此处不交付正文或授予读权。
// 协议回答按原 step 验证，空用途只供拒绝迟到的停止决定，不证明业务成功。
// 仅在原任务还有权续验时传入 verify。首代未补回答时按顺序交给它核实选中的轮次号。
func AnswerDigest(d *local.Data, session, job, input, step string, verify func(string) bool) (string, error) {
	if !digest.MatchString(session) || !digest.MatchString(job) || !digest.MatchString(input) {
		return "", ErrInput
	}
	r, err := readRecord(d, session, job)
	if err != nil {
		return "", err
	}
	if r.Input.Digest() != input {
		return "", local.ErrDamaged
	}
	if r.Answer != "" {
		if step != "" && !r.validAnswer(step) {
			return "", local.ErrDamaged
		}
		return textDigest(r.Answer), nil
	}
	if verify != nil {
		for _, prior := range r.History {
			if !verify(prior) {
				return "", local.ErrDamaged
			}
		}
	}
	return "", nil
}

// Load 绑定会话读权和原任务。返回的值不含派发许可，交付时仍须复核。
func Load(ctx context.Context, d *local.Data, p *policy.Policy, read, session, job string) (Turn, error) {
	if !p.BoundTo(d) || !digest.MatchString(session) || !digest.MatchString(job) {
		return Turn{}, ErrInput
	}
	release, err := p.Acquire(ctx, policy.Access{Action: policy.Read, Source: "chat", Collection: "offline", Record: session, Grant: read})
	if err != nil {
		return Turn{}, err
	}
	defer release()
	r, err := readRecord(d, session, job)
	return r.Turn, err
}

// 仅在会话模块内解码。核对发布和授权读取须对同一代消息做相同的结构与身份检查。
func readRecord(d *local.Data, session, job string) (Record, error) {
	snap, err := d.ReadSnapshot("chat", job)
	var r Record
	if err != nil || json.Unmarshal(snap.Body, &r, json.RejectUnknownMembers(true)) != nil || r.Session != session || r.Job != job || !textOK(r.Question) || !(snap.Revision == 1 && r.Answer == "" || snap.Revision == 2 && textOK(r.Answer)) {
		return Record{}, local.ErrDamaged
	}
	// 缺省历史和空数组能解出等值输入。派发和续写均只能使用原件的完整编码。
	raw, err := json.Marshal(r)
	if err != nil || !bytes.Equal(raw, snap.Body) {
		return Record{}, local.ErrDamaged
	}
	return r, nil
}

// Sample 只根据核准过的消息选择内置回答，供离线接管和重启时逐字核对。
// 没有前一轮时不会借用其他会话的答案。
func Sample(messages []policy.Message) string {
	if len(messages) < 2 {
		return ""
	}
	last := messages[len(messages)-1].Content
	if strings.Contains(last, "只回复收到") {
		return "收到"
	}
	if strings.Contains(last, "B 是什么") {
		for i := len(messages) - 3; i > 0; i -= 2 {
			if strings.Contains(messages[i].Content, "B 是骑车") {
				return "骑车"
			}
		}
		return "本轮没有提供 B 的信息。"
	}
	return "这是知年的离线模拟回答。可以试着输入“本次活动 A 是步行，B 是骑车。请只回复收到”，再勾选这轮问答追问“刚才的 B 是什么？”"
}

// Compose 只接受已按同一会话的签收顺序查询的完整轮次，逐条重读原问题和回答。
// 即使交接方提供同文的另一轮，缺少本会话的消息依据也不能成为上文。
func Compose(ctx context.Context, d *local.Data, p *policy.Policy, base policy.Dialogue, in Input, completed []string, available int) (policy.Dialogue, error) {
	if len(in.History) > 32 {
		return policy.Dialogue{}, ErrInput
	}
	var turns []Turn
	for _, id := range completed {
		if len(turns) == len(in.History) || in.History[len(turns)] != id {
			continue
		}
		t, err := Load(ctx, d, p, base.Read, base.Session, id)
		if err != nil {
			return policy.Dialogue{}, err
		}
		turns = append(turns, t)
	}
	messages, err := Prepare(in, turns, available)
	if err != nil {
		return policy.Dialogue{}, err
	}
	base.Step, base.Template = policy.Ask, "ask-v1"
	base.History, base.Messages = in.History, messages
	return base, nil
}
