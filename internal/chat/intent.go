package chat

import (
	"encoding/json/v2"
	"regexp"
	"strings"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// Intent 只包含本句可核实的操作建议和原值。没有对象标识、许可或执行结果。
type Intent struct {
	// Action 为概况、查找、改短码、澄清、文本说明或已核对的词典工具请求。
	Action string `json:"action"`
	// Value 为原句明确指定的查询词或短码，工具请求只展示函数名，未调用时可展示文本说明。
	Value string `json:"value,omitzero"`
}

const intentInstruction = "只识别这一句词典要求，返回一个 JSON 对象。action 仅可用 summary、find、code、clarify。find 和 code 还需 value，逐字取本句中明确指定的查询词或新短码。无法确定用 clarify。不得补充对象、调用工具或声称已执行。"

// 旧任务的批准与结果键都包含原指令字节，恢复时不能追加新示例。
const objectInstructionV2 = intentInstruction + ` 仅返回 JSON。示例：{"action":"code","value":"demo"}。否定、多个新值或新旧不清时返回 {"action":"clarify"}。`

const objectInstructionV3 = `只识别本句的词典操作，返回一个 JSON 对象。action 只可用 code、find、summary 或 clarify。
词条由本机定位。用户说“它”“刚找到的那条”时无需提供词条名或旧码，不能仅因指代返回 clarify。
要求更换短码或简码且唯一的新码明确时，action 用 code，value 逐字取新码。查找用 find，value 逐字取查询词。查看概况只返回 {"action":"summary"}。
否定、假设、多个新值、新旧不清或操作不明确时只返回 {"action":"clarify"}。不得猜补对象、添加字段、授权、执行或声称已执行。
改码示例 “请把它的简码设为 hylw”返回 {"action":"code","value":"hylw"}。
澄清示例 “不要把这条的短码换成 abcd”返回 {"action":"clarify"}。`

// Understand 不合并上文、词典结果或前一轮建议。后续匹配只在本机另做。
func Understand(base policy.Dialogue, in Input, available int) (policy.Dialogue, error) {
	return intentDialogue(base, in, available, "intent-v1", intentInstruction)
}

func intentDialogue(base policy.Dialogue, in Input, available int, template, instruction string) (policy.Dialogue, error) {
	if !textOK(in.Question) || len(in.History) != 0 || len(base.History) != 0 || len(base.Messages) != 0 {
		return policy.Dialogue{}, ErrInput
	}
	base.Step, base.Template = policy.Understand, template
	base.Messages = []policy.Message{{Role: "system", Content: instruction}, {Role: "user", Content: in.Question}}
	if !policy.MessagesFit(base.Messages, available) {
		return policy.Dialogue{}, ErrLength
	}
	return base, nil
}

// UnderstandObject 为协议预览构建单句请求。连续对话按本轮提供工具，恢复时只用原签收版本。
func UnderstandObject(base policy.Dialogue, in Input, available int) (policy.Dialogue, error) {
	if len(in.Question) > dictionaryInputBytes {
		return policy.Dialogue{}, ErrLength
	}
	switch base.Template {
	case policy.ToolsV2:
		return intentDialogue(base, in, available, policy.ToolsV2, inlineInstruction)
	case policy.ToolsV1:
		return intentDialogue(base, in, available, policy.ToolsV1, toolInstruction)
	case "", policy.IntentV3:
		return intentDialogue(base, in, available, policy.IntentV3, objectInstructionV3)
	case policy.IntentV2:
		return intentDialogue(base, in, available, policy.IntentV2, objectInstructionV2)
	default:
		return policy.Dialogue{}, ErrInput
	}
}

var (
	intentCode = regexp.MustCompile(`^(?:刚那条的|这条的|把它的|把刚才的|把)?(?:短码|简码)(?:我想换一个[，, ]*就用|换成|改成|改为|设为)\s*([a-z0-9]+)\s*(?:吧)?[。！!]?$`)
	intentFind = regexp.MustCompile(`^(?:查一下|查找|查一查|有没有|查)\s*([\p{L}\p{N}_.+-]{1,64})[？?。]?$`)
)

// 原固定样本仍按整句核对。新说法与本机改码共用同一规则，不扩展可带出的信息。
func explicitIntent(question string) Intent {
	q := strings.TrimSpace(question)
	if m := intentCode.FindStringSubmatch(q); m != nil {
		return Intent{Action: "code", Value: m[1]}
	}
	if len(question) <= dictionaryInputBytes {
		if code := relativeCode(q); code != "" {
			return Intent{Action: "code", Value: code}
		}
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

// SampleClarification 是固定演示曾返回的澄清原文。只供按已接管的指纹恢复。
const SampleClarification = `{"action":"clarify"}`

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
