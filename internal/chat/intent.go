package chat

import (
	"encoding/json/v2"
	"regexp"
	"strings"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// Intent 只包含本句可核实的操作建议和原值。没有对象标识、许可或执行结果。
type Intent struct {
	// Action 为概况、查找、改短码或需要澄清。
	Action string `json:"action"`
	// Value 必须是用户明确指定的整个查询词或短码。
	Value string `json:"value,omitzero"`
}

const intentInstruction = "只识别这一句词典要求，返回一个 JSON 对象。action 仅可用 summary、find、code、clarify。find 和 code 还需 value，逐字取本句中明确指定的查询词或新短码。无法确定用 clarify。不得补充对象、调用工具或声称已执行。"

// Understand 不合并上文、词典结果或前一轮建议。后续匹配只在本机另做。
func Understand(base policy.Dialogue, in Input, available int) (policy.Dialogue, error) {
	if !textOK(in.Question) || len(in.History) != 0 || len(base.History) != 0 || len(base.Messages) != 0 {
		return policy.Dialogue{}, ErrInput
	}
	base.Step, base.Template = policy.Understand, "intent-v1"
	base.Messages = []policy.Message{{Role: "system", Content: intentInstruction}, {Role: "user", Content: in.Question}}
	if !policy.MessagesFit(base.Messages, available) {
		return policy.Dialogue{}, ErrLength
	}
	return base, nil
}

// UnderstandObject 为正式与隔离协议提供单句意图和独立的 JSON 示例，不带上文或本机对象。
func UnderstandObject(base policy.Dialogue, in Input, available int) (policy.Dialogue, error) {
	if len(in.Question) > dictionaryInputBytes {
		return policy.Dialogue{}, ErrLength
	}
	q, err := Understand(base, in, available)
	if err != nil {
		return policy.Dialogue{}, err
	}
	q.Template = "intent-v2"
	q.Messages[0].Content += ` 仅返回 JSON。示例：{"action":"code","value":"demo"}。否定、多个新值或新旧不清时返回 {"action":"clarify"}。`
	if !policy.MessagesFit(q.Messages, available) {
		return policy.Dialogue{}, ErrLength
	}
	return q, nil
}

var (
	intentCode = regexp.MustCompile(`^(?:刚那条的|这条的|把它的|把刚才的|把)?(?:短码|简码)(?:我想换一个[，, ]*就用|换成|改成|改为|设为)\s*([a-z0-9]+)\s*(?:吧)?[。！!]?$`)
	intentFind = regexp.MustCompile(`^(?:查一下|查找|查一查|有没有|查)\s*([\p{L}\p{N}_.+-]{1,64})[？?。]?$`)
)

// 离线替身和验收都只允许可独立复核的一小组完整句式。其余情况交由用户澄清。
func explicitIntent(question string) Intent {
	q := strings.TrimSpace(question)
	if m := intentCode.FindStringSubmatch(q); m != nil {
		return Intent{Action: "code", Value: m[1]}
	}
	switch strings.TrimSpace(strings.TrimRight(q, "？?。")) {
	case "查", "查一下", "查找", "查一查", "有没有":
		return Intent{Action: "clarify"}
	case "我的词典现在怎么样", "词典概况", "看看我的词典", "查看词典":
		return Intent{Action: "summary"}
	}
	if m := intentFind.FindStringSubmatch(q); m != nil {
		return Intent{Action: "find", Value: m[1]}
	}
	return Intent{Action: "clarify"}
}

// 模板只接收一个严格的对象。空字符串、显式 null、重复键和额外成员不能代替缺省字段。
func decodeIntent(question, raw string) (Intent, error) {
	var v Intent
	if len(raw) > 1024 || !textOK(question) || json.Unmarshal([]byte(raw), &v, json.RejectUnknownMembers(true)) != nil {
		return Intent{}, ErrInput
	}
	var fields map[string]any
	if json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 1 && len(fields) != 2 || (v.Value == "") != (len(fields) == 1) {
		return Intent{}, ErrInput
	}
	switch v.Action {
	case "summary", "clarify":
		if v.Value != "" {
			return Intent{}, ErrInput
		}
	case "code", "find":
		if v.Value == "" {
			return Intent{}, ErrInput
		}
	default:
		return Intent{}, ErrInput
	}
	return v, nil
}

// VerifyIntent 保留旧演示的整句核对。新版对象使用独立的 VerifyObjectIntent。
func VerifyIntent(question, raw string) (Intent, error) {
	v, err := decodeIntent(question, raw)
	if err != nil {
		return Intent{}, err
	}
	if v.Action == "clarify" && v.Value == "" {
		return v, nil
	}
	if v != explicitIntent(question) {
		return Intent{}, ErrInput
	}
	return v, nil
}

// Simulate 对获准用途生成固定样本。重启后仅按已接管的回答指纹核对，不补发请求。
func Simulate(d policy.Dialogue) string {
	switch d.Step {
	case policy.Ask:
		return Sample(d.Messages)
	case policy.Understand:
		if len(d.Messages) == 2 {
			raw, _ := json.Marshal(explicitIntent(d.Messages[1].Content))
			return string(raw)
		}
	}
	return ""
}
