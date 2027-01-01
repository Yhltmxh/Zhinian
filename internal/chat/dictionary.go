package chat

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Operation 是本机可核对的要求，不能携带模型猜测的内部编号或权限。
type Operation struct {
	// Change 仅供核对本轮操作。查询和未解决的歧义不带变更。
	Change Change `json:"change,omitzero"`
	// Action 只表达要查询或准备什么。clarify 时不能执行。
	Action string `json:"action"`
	// Term 为用户明确指定的查找条件。
	Term string `json:"term,omitzero"`
	// From 为指定的比较起点。
	From uint64 `json:"from,omitzero"`
	// To 为指定的比较终点。
	To uint64 `json:"to,omitzero"`
}

// 本机词典操作和模型意图在分词前按同一原句字节上限检查。
const dictionaryInputBytes = 2048

var (
	compareRequest = regexp.MustCompile(`^(?:比较|对比)\s*第?\s*(\d+)\s*版?\s*(?:和|与|到|→|、)\s*第?\s*(\d+)\s*版?(?:的)?(?:差异|区别)?$`)
	findRequest    = regexp.MustCompile(`^(?:有没有|查一下|查一查|查找|查询|按拼音查|按短码查|查短码|查拼音|查词条|查词|短码|拼音|查)\s*[:：]?\s*(.+)$`)
)

// Recognize 只识别约定的词典句式或手工指定的查询条件。没有匹配时请人说明，不自动发送。
func Recognize(text, mode string) (Operation, error) {
	if !textOK(text) || len(text) > dictionaryInputBytes || (mode != "" && mode != "query" && mode != "edit") {
		return Operation{}, ErrInput
	}
	q := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(text), "？?。！!"))
	clarification := Operation{Action: "clarify"}
	switch q {
	case "我的词典现在怎么样", "我的词典现在怎么样了", "查看词典", "词典概况", "看看我的词典", "现在呢", "我的词典", "词典情况", "查看词典概况":
		return Operation{Action: "summary"}, nil
	case "列出所有词条", "词条列表", "列出词条", "全部词条", "查看词条":
		return Operation{Action: "entries"}, nil
	case "查重", "有哪些重码", "看看有哪些重码", "查看冲突", "查看重码", "检查冲突", "查重复和冲突", "重复和冲突", "有哪些冲突":
		return Operation{Action: "conflicts"}, nil
	case "哪些建议暂缓了", "查看暂缓":
		return Operation{Action: "held"}, nil
	case "查看拒绝":
		return Operation{Action: "rejected"}, nil
	case "查看待审":
		return Operation{Action: "pending"}, nil
	case "上次为什么没采用", "它的出处", "看看它的出处", "这条的出处":
		return Operation{Action: "focus"}, nil
	case "候选状态", "查看建议", "查看候选":
		return Operation{Action: "candidates"}, nil
	case "最近导出了哪一版", "最近导出", "导出记录", "查看最近导出":
		return Operation{Action: "exports"}, nil
	case "帮我导出最新版", "导出最新版", "导出词典", "导出最新词典":
		return Operation{Action: "export"}, nil
	case "", "查", "查找", "查询", "有没有", "查一查", "查一下", "查词条", "查词", "按拼音查", "按短码查", "短码", "拼音", "查拼音", "查短码":
		return clarification, nil
	}
	if mode != "query" {
		if op, ok := editRequest(q); ok {
			return op, nil
		}
	}
	if m := compareRequest.FindStringSubmatch(q); m != nil {
		a, ea := strconv.ParseUint(m[1], 10, 53)
		b, eb := strconv.ParseUint(m[2], 10, 53)
		if ea != nil || eb != nil || a == 0 || b == 0 || a == b {
			return clarification, nil
		}
		return Operation{Action: "compare", From: a, To: b}, nil
	}
	q = strings.TrimSuffix(strings.TrimSuffix(q, "？上次为什么没采用"), "?上次为什么没采用")
	if m := findRequest.FindStringSubmatch(q); m != nil {
		q = strings.TrimSpace(m[1])
	} else if mode != "query" {
		return clarification, nil
	}
	if utf8.RuneCountInString(q) > 256 || strings.ContainsAny(q, "\n\r；;，？?") || q == "" {
		return clarification, nil
	}
	return Operation{Action: "find", Term: strings.Trim(q, "“”「」\"")}, nil
}
