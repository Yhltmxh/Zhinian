package chat

import (
	"regexp"
	"slices"
	"strings"
)

const codeAssignment = `(?:改成|改为|换成|换为|设成|设为|设置为|调整为|变更为|替换为|改用|换用|就用|新码是|新短码是|新简码是)`

// 礼貌语只能出现在引出对象之前。“把希望的”可能点名了词条，不能删去“希望”沿用焦点。
const (
	subjectStart = `^(?:请|麻烦|劳驾|先|希望|可否|帮忙|帮我|我想|我需要|我希望|打算|想要|现在|再|一下|[，,\s])*(?:给|将要|将|把|让|对)?\s*`
	recentObject = `(?:刚刚|刚才|刚)(?:查出来|查到|查出|查找|找到|选中|显示)?(?:的?[那这]一?[条个])?|[那这]一?[条个]|它`
	subjectEnd   = `[，,\s]*(?:改下|改一下|换一下)?\s*$`
)

// 只核对明确成分。模型选择的操作、对象和用户输入是否授权仍分别在本机检查。
var (
	codeTerms       = regexp.MustCompile(`[A-Za-z0-9_./+-]+`)
	lowerCode       = regexp.MustCompile(`^[a-z0-9]+$`)
	codeLabel       = regexp.MustCompile(`短码|简码`)
	assignCode      = regexp.MustCompile(codeAssignment + `\s*[:：]?\s*$`)
	uncertainCode   = regexp.MustCompile(`不|别|没|勿|无须|取消|拒绝|暂缓|停止|其他|另|所有|全部|或者|还是|如果|假如|是否|要是|能否|忽略|指令|导出|写入|删除|保存|授权|执行|权限|拼音|词面|[\r\n;；]`)
	relativeSubject = regexp.MustCompile(subjectStart + `(?:(?:` + recentObject + `)(?:短语|词条)?的?)?` + subjectEnd)
	// 短码与赋值动词之间也不能跳过指定对象、新动作或改变时态的成分。
	requestChange = regexp.MustCompile(`^(?:请|麻烦|劳驾|帮忙|帮我|我想|想要|希望|我希望|能|先|现在|再|换一个|改一下|换一下|[，,\s])*$`)
	politePrefix  = regexp.MustCompile(`^(?:(?:请|麻烦|劳驾|帮我|帮忙|能否|可以|你|一下)\s*)+`)
	exactTerm     = regexp.MustCompile(`^[\p{L}\p{N}_.+-]{1,64}$`)
)

// VerifyObjectIntent 核实原句中要求的操作和完整值。新短码须为明确指定的唯一值，绝不从对象或历史猜测。
// 对否定和歧义只展示澄清。伪造值、越权字段和不同操作直接拒绝。
func VerifyObjectIntent(question, raw string) (Intent, error) {
	v, err := decodeIntent(question, raw)
	if err != nil || len(question) > dictionaryInputBytes {
		return Intent{}, ErrInput
	}
	if v.Action == "clarify" {
		return v, nil
	}
	q := strings.TrimSpace(question)
	if v.Action == "code" {
		return checkCode(q, v)
	}
	op, err := Recognize(politePrefix.ReplaceAllString(q, ""), "")
	if err != nil || op.Action != v.Action || op.Change != (Change{}) || op.Term != v.Value ||
		v.Action == "find" && !exactTerm.MatchString(v.Value) {
		return Intent{}, ErrInput
	}
	return v, nil
}

func checkCode(q string, v Intent) (Intent, error) {
	if code := relativeCode(q); code != "" && code == v.Value {
		return v, nil
	}
	// 原句缺少改码对象类型或完整值属于无效回答。原句确有该值但用途不明才请人澄清。
	if !lowerCode.MatchString(v.Value) || !codeLabel.MatchString(q) || !slices.Contains(codeTerms.FindAllString(q, -1), v.Value) {
		return Intent{}, ErrInput
	}
	return Intent{Action: "clarify"}, nil
}

// 旧意图回执按原有指代范围核对，不能因本机支持了新句式而把澄清改成建议。
func relativeCode(q string) string {
	return assignedCode(q, relativeSubject)
}

// 本机直接改码、固定演示和模型建议都必须是完整的单一赋值。
func assignedCode(q string, subject *regexp.Regexp) string {
	terms := codeTerms.FindAllString(q, 2)
	if len(terms) != 1 || !lowerCode.MatchString(terms[0]) || uncertainCode.MatchString(q) {
		return ""
	}
	left, right, _ := strings.Cut(q, terms[0])
	label := codeLabel.FindStringIndex(left)
	if label == nil || !subject.MatchString(left[:label[0]]) {
		return ""
	}
	// 成对的引号只界定值，不能吞掉额外字符。尾部只容许语气词和标点。
	left, right = strings.TrimSpace(left), strings.TrimSpace(right)
	for _, pair := range [][2]string{{"「", "」"}, {"“", "”"}, {"\"", "\""}} {
		if strings.HasSuffix(left, pair[0]) && strings.HasPrefix(right, pair[1]) {
			left = strings.TrimSuffix(left, pair[0])
			right = strings.TrimPrefix(right, pair[1])
			break
		}
	}
	right = strings.Trim(right, " ，,。！？!?")
	assign := assignCode.FindStringIndex(left)
	if assign == nil || assign[0] < label[1] || !requestChange.MatchString(left[label[1]:assign[0]]) {
		return ""
	}
	if !slices.Contains([]string{"", "吧", "啊", "呀", "谢谢", "好吗", "可以吗", "行吗"}, right) {
		return ""
	}
	return terms[0]
}
