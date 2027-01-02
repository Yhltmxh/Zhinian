package model

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"reflect"
	"regexp"
	"slices"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

// ErrPending 表示已有重叠的调用尚未查清。不能换批准、换模型或扩批重发。
var ErrPending = errors.New("请先核对已有模型请求")

const (
	prepared = "prepared"
	sending  = "sending"
	unknown  = "unknown"
	notSent  = "not_sent"
	received = "received"
	limited  = "limited"
	rejected = "rejected"
	invalid  = "invalid"
)

var (
	digestPattern = regexp.MustCompile("^[a-f0-9]{64}$")
	stepPattern   = regexp.MustCompile("^[a-z][a-z0-9_.-]{0,63}$")
)

// 每个任务只签收一个逻辑步骤和一次发送。审批、请求与去重各用自己的证据。
type intent struct {
	// Mode 区分本机隔离与正式传输。缺省仍是旧版合成试验。
	Mode string `json:"mode,omitzero"`
	// Loopback 只指本机合成协议试验。正式请求由 Mode 单独标明。
	Loopback bool `json:"loopback,omitzero"`
	// Job 是签收号，丢回执后仍按同一编号核对。
	Job string `json:"job"`
	// Step 固定业务用途，模型或模板变化不影响未决检查。
	Step string `json:"step"`
	// Scope 是原批准所覆盖的完整清单摘要。
	Scope string `json:"scope"`
	// Approval 只允许被这一项任务使用。
	Approval string `json:"approval"`
	// Recipient 包括服务、账号、模型、技术上限及选项修订的指纹。
	Recipient string `json:"recipient"`
	// Service 绑定服务范围，用于暂停同一平台的后续请求，不按本地别名判断。
	Service string `json:"service"`
	// Model 是用户核对过的模型标识，汇总时不得改用最新设置。
	Model string `json:"model"`
	// Custom 只标识已核实的自定义正式服务。旧尝试与预设保持原编码。
	Custom bool `json:"custom,omitzero"`
	// Request 由调用入口从最终不可变载荷计算，不存请求正文。
	Request string `json:"request"`
	// Result 用于匹配已有回答。笔记建议按内容和模型策略复用，问答还绑定会话、轮次与读写许可。
	Result string `json:"result"`
	// Retry 绑定重叠的失败及结果无法取回的证据。没有核对风险不能重发。
	Retry string `json:"retry,omitzero"`
	// Evidence 是同一步骤可能重叠的来源依据，不含路径、原文和许可。
	Evidence []string `json:"evidence"`
}

func hashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// 旧回环协议、隔离试验和正式服务都从原回执恢复，固定演示不保存回答副本。
func (c intent) storesResponse() bool { return c.Loopback || c.Mode == "live" }

func (c intent) valid() bool {
	if c.Custom && c.Mode != "live" || c.Mode != "" && (!stagedMode(c.Mode) || (c.Mode == "isolated") != c.Loopback) {
		return false
	}
	if c.Retry != "" && !digestPattern.MatchString(c.Retry) {
		return false
	}
	if !stepPattern.MatchString(c.Step) || !modelName.MatchString(c.Model) || len(c.Approval) != 65 || c.Approval[0] != 'G' || len(c.Evidence) == 0 || len(c.Evidence) > 130 {
		return false
	}
	for _, v := range []string{c.Job, c.Scope, c.Approval[1:], c.Recipient, c.Service, c.Request, c.Result} {
		if !digestPattern.MatchString(v) {
			return false
		}
	}
	for _, v := range c.Evidence {
		if !digestPattern.MatchString(v) {
			return false
		}
	}
	return true
}

func (c intent) same(other intent) bool { return reflect.DeepEqual(c, other) }

// 已接单但未能核清送达时，不以新接收方、新分段或不同结果键作为安全依据。
func (c intent) overlaps(other intent) bool {
	if c.Mode != other.Mode || c.Step != other.Step {
		return false
	}
	if c.Result == other.Result {
		return true
	}
	for _, v := range c.Evidence {
		if slices.Contains(other.Evidence, v) {
			return true
		}
	}
	return false
}

type attempt struct {
	// Schema 为 1。旧程序不得重写未知代。
	Schema int `json:"schema"`
	// ID 与任务一一对应，只作本机核账，不发给服务。
	ID string `json:"id"`
	// Simulation 隔离试验与正式记录，必须与本次传输模式一致。
	Simulation bool `json:"simulation"`
	// Intent 在首次登记后不可变。
	Intent intent `json:"intent"`
	// State 记录送达事实，不能据用量反推。
	State string `json:"state"`
	// Started 记录首次登记时间，查询时不随重启或补报改变。
	Started time.Time `json:"started"`
	// ResponseID 只存经校验的响应编号的摘要，不向调用者返回原值。
	ResponseID string `json:"responseID,omitzero"`
	// RequestID 单独关联平台的请求标识摘要，缺失或不合格时为空。
	RequestID string `json:"requestID,omitzero"`
	// RequestNumber 仅保存已验证的本机接收编号，便于送达不明时逐次核对。
	RequestNumber string `json:"requestNumber,omitzero"`
	// Reason 为本机归类的失败原因，禁止使用服务错误文本。
	Reason string `json:"reason,omitzero"`
	// Response 仅按原许可暂存已收到的纯文本。凭据、扩展和原报文不落盘。
	Response string `json:"response,omitzero"`
	// Removal 仅用于协议暂存。第一代清除时留下标志，第二代覆盖旧槽才算完成。
	Removal string `json:"removal,omitzero"`
	// NeedsCheck 表示暂存已失权，清理时业务证据暂不可核。只有原任务能补判正式结果。
	NeedsCheck bool `json:"needsCheck,omitzero"`
	// Answer 只保留完整回答的摘要。普通离线任务仍按随程序交付的固定样本核对。
	Answer string `json:"answer,omitzero"`
	// Resumed 仅在用户另批后记下所核对的服务限流记录，完整回答才可解除暂停。
	Resumed string `json:"resumed,omitzero"`
	// Failure 在明确失败时才生成，确保先于失败签发的批准不能作为重批。
	Failure string `json:"failure,omitzero"`
	// Tokens 只留三个读数，缺失时与已知为零分别处理。
	Tokens   *reading `json:"tokens,omitzero"`
	revision uint64
}

func attemptID(job string) string { return hashBytes([]byte("offline-attempt-v1\x00" + job)) }

func (a attempt) valid() bool {
	if a.RequestNumber != "" && (a.Intent.Mode != "isolated" || !trialNumber.MatchString(a.RequestNumber) || a.RequestID != hashBytes([]byte(a.RequestNumber))) {
		return false
	}
	if a.ResponseID != "" && !digestPattern.MatchString(a.ResponseID) || a.RequestID != "" && !digestPattern.MatchString(a.RequestID) {
		return false
	}
	if (a.ResponseID != "" || a.RequestID != "" || a.Reason != "") && !stagedMode(a.Intent.Mode) {
		return false
	}
	switch a.Reason {
	case "unavailable":
		if a.State != received || a.Intent.Step != "chat.ask" && a.Intent.Step != "dictionary.intent" || a.Removal == "" {
			return false
		}
	case "declined", "stage", "source":
		if a.State != invalid || a.Intent.Step != "dictionary.suggest" || a.Removal == "" {
			return false
		}
	case "auth", "balance":
		if a.State != rejected {
			return false
		}
	case "rate":
		if a.State != limited {
			return false
		}
	case "":
	default:
		return false
	}
	u := a.usage()
	if u.Input < -2 || u.Output < -2 || u.Total < -3 || a.Started.IsZero() {
		return false
	}
	if a.Resumed != "" && (!digestPattern.MatchString(a.Resumed) || a.Intent.Retry == "") {
		return false
	}
	if a.failed() && !digestPattern.MatchString(a.Failure) || !a.failed() && a.Failure != "" {
		return false
	}
	if a.Schema != 1 || a.Simulation != (a.Intent.Mode != "live") || !a.Intent.valid() || a.ID != attemptID(a.Intent.Job) {
		return false
	}
	if a.NeedsCheck && (!stagedMode(a.Intent.Mode) || a.State != received || a.Removal == "" || a.Reason != "") {
		return false
	}
	if a.Removal != "" {
		if !a.Intent.storesResponse() || a.Response != "" || a.State != received && a.State != invalid || a.Removal != "clearing" && a.Removal != "cleared" {
			return false
		}
	} else if a.Intent.storesResponse() && a.State == received {
		if a.Response == "" || len(a.Response) > 64<<10 || hashBytes([]byte(a.Response)) != a.Answer {
			return false
		}
	} else if a.Response != "" {
		return false
	}
	switch a.State {
	case prepared, notSent:
		return a.Tokens == nil && a.Answer == ""
	case sending, unknown, limited, rejected, invalid:
		return a.Answer == ""
	case received:
		return digestPattern.MatchString(a.Answer)
	}
	return false
}

// 记录缺项、未知字段或改名都无法证明已有请求未送达。严格复核规范编码，禁止跳过损坏项另发。
func readAttempt(d *local.Data, id string) (attempt, error) {
	s, err := d.ReadSnapshot("attempts", id)
	var a attempt
	if err != nil || json.Unmarshal(s.Body, &a, json.RejectUnknownMembers(true)) != nil || !a.valid() || a.ID != id {
		return attempt{}, ErrStorage
	}
	b, err := json.Marshal(a)
	if err != nil || !bytes.Equal(b, s.Body) {
		return attempt{}, ErrStorage
	}
	a.revision = s.Revision
	return a, nil
}

// 调用者持有数据根的提交锁。快照保存错误可能发生在发布后，只能重新查账。
func writeAttempt(d *local.Data, a attempt) (attempt, error) {
	return commitAttempt(d, a, nil)
}

// 新回执或补记用量在重写暂存时必须持有发布复核函数。
func commitAttempt(d *local.Data, a attempt, current func() bool) (attempt, error) {
	if a.failed() && a.Failure == "" {
		a.Failure = hashBytes([]byte(rand.Text()))
	}
	if !a.valid() {
		return attempt{}, ErrInvalid
	}
	b, err := json.Marshal(a)
	if err != nil {
		return attempt{}, ErrInvalid
	}
	var s local.Snapshot
	if stagedMode(a.Intent.Mode) && a.Response != "" {
		s, err = d.SaveStagedResponse(a.ID, a.revision, b, current)
		if errors.Is(err, local.ErrStageExpired) {
			return attempt{}, err
		}
	} else {
		s, err = d.SaveSnapshot("attempts", a.ID, a.revision, b)
	}
	if err != nil {
		return attempt{}, ErrStorage
	}
	a.revision = s.Revision
	return a, nil
}

// 来自已核实的批准清单，独立于待登记的最终请求。仅供模型入口在本次核对期间使用。
type permission struct {
	job, approval, step, scope, recipient, model, retry string
}

// 只有首次成功落盘才返回 true。查回旧记录只能核账，不能继续移交给传输。
// 查重和发布在同一锁内，即使另一任务换了命令键也不得并发登记重叠步骤。
func (q Request) prepare(ctx context.Context, d *local.Data, c intent, grant permission) (attempt, bool, error) {
	c.Evidence = slices.Clone(c.Evidence)
	if !c.valid() {
		return attempt{}, false, ErrInvalid
	}
	if grant != (permission{c.Job, c.Approval, c.Step, c.Scope, c.Recipient, c.Model, c.Retry}) {
		return attempt{}, false, ErrConflict
	}
	lock := d.CommitLock()
	lock.Lock()
	defer lock.Unlock()
	if err := ctx.Err(); err != nil {
		return attempt{}, false, err
	}
	prior, previous, err := q.scan(ctx, d, c)
	if err != nil {
		return attempt{}, false, err
	}
	if prior.ID != "" {
		return prior, false, nil
	}
	if err := previous.check(grant.retry); err != nil {
		return attempt{}, false, err
	}
	a, err := writeAttempt(d, attempt{Schema: 1, ID: attemptID(c.Job), Simulation: c.Mode != "live", Started: time.Now().UTC(), Intent: c, Resumed: previous.limit, State: prepared})
	return a, err == nil, err
}

// 原尝试和状态转移都必须在锁内复核。禁止以迟到的进度覆盖终态。
func updateAttempt(d *local.Data, a attempt) (attempt, error) {
	lock := d.CommitLock()
	lock.Lock()
	defer lock.Unlock()
	old, err := readAttempt(d, a.ID)
	if err != nil {
		return attempt{}, err
	}
	if a.revision != old.revision || !a.Intent.same(old.Intent) || !a.Started.Equal(old.Started) || !transition(old.State, a.State) {
		return attempt{}, ErrConflict
	}
	return writeAttempt(d, a)
}

func transition(from, to string) bool {
	switch from {
	case prepared:
		return to == sending || to == notSent
	case sending:
		return to == unknown || to == received || to == limited || to == rejected || to == invalid
	case received:
		return to == invalid
	}
	return false
}
