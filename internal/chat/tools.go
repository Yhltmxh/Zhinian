package chat

import (
	"encoding/json/v2"
	"maps"
	"regexp"
	"strconv"
	"strings"
)

// 旧版批准固定了整条指令，不能用新的话术重算。
const toolInstruction = "你帮助用户维护知年的个人词和快捷短语。只处理本句明确提出的请求。查询用 dictionary_query，更改用 dictionary_update。一次最多请求一个工具。查询词、词面和编码须照抄本句。它、这句、刚才那条用 target=current，由本机定位。未提供的参数不要传。否定、假设、多个新值或含义不清时不调用工具。不要猜测内容、代用户确认或声称已保存。"

const inlineInstruction = `你是知年对话助手。根据本句判断是否需要操作用户的个人词典。
只在明确要求查词或改词时调用一次 dictionary_query 或 dictionary_update。查某词用 find，词典概况用 summary。指代“它”“这句”时更新目标用 current，由本机定位。词面、查询词和编码必须逐字取自本句，不要补写或猜测。新增时纯汉字个人词用 word，英文、符号或快捷短语用 phrase。未给拼音或短码也可提出新增，省略 code，由用户在本机补全。调用时只返回工具请求，不附带文字。
普通讨论直接回答。遇到否定、引用、多个新值、目标不明或其他无法确认的操作，只用简短文字说明或追问。你看不到本机内容，不得声称查到、批准、保存或部署。`

// ToolExplanation 只接受传输层明确标记的纯文本，不能把其中的 JSON 再解释成函数。
func ToolExplanation(raw string) (string, bool) {
	var reply map[string]string
	if len(raw) > 64<<10 || json.Unmarshal([]byte(raw), &reply) != nil || len(reply) != 1 || !textOK(reply["text"]) {
		return "", false
	}
	return reply["text"], true
}

const (
	dictionaryName = `(?:我的|这个)?(?:个人|本机)?(?:词典|词库|词表)(?:里面|里|中)?`
	// 名称在动词后时只接收明确引出的词面，不能把“添加词条怎么做”当成词条。
	addNamed  = `^(?:(?:在|往|向|给)` + dictionaryName + `\s*(?:新增|添加|加入|加)(?:一[个条])?(?:新?词条?)?|(?:新增|添加|加入|加)(?:一[个条])?新?词条)\s*[:：，,]?\s*(?:叫(?:做|作)?)?\s*([“「"].+[”」"])`
	addCode   = `(?:[，, ]+\s*(拼音|短码|简码)\s*(?:是|用)?\s*[:：]?\s*([a-z0-9 ]+))?$`
	showBook  = `^(?:现在)?(?:查看|查一下|看看|看一下|查询)?\s*` + dictionaryName
	addTarget = `^(?:我想|我想要|顺便|顺手|再|也)?(?:帮我)?(?:把|将)\s*(.+?)\s*(?:加进|加到|加入|添加到|添加进|收进|收录到|存到)` + dictionaryName
)

var (
	quotePairs    = strings.NewReplacer("『", "「", "』", "」", "‘", "“", "’", "”")
	bookSummary   = regexp.MustCompile(showBook + `(?:现在)?(?:的?概况|的?情况|怎么样了?)?$`)
	bookEntries   = regexp.MustCompile(showBook + `(?:现在)?都?有(?:哪些|什么|啥)(?:词条|词|内容)?$`)
	bookContains  = regexp.MustCompile(showBook + `有\s*([“「"].+[”」"])\s*吗?$`)
	inDictionary  = regexp.MustCompile(`^(?:查一下|查查|看看)?\s*(.+?)\s*在不在` + dictionaryName + `$`)
	renameEntry   = regexp.MustCompile(`^(?:把|将)\s*` + dictionaryName + `的\s*([“「"].+[”」"])\s*(?:改成|改为|换成|换为)\s*([“「"].+[”」"])$`)
	bookSearch    = regexp.MustCompile(`^(?:(?:查查|查一下|查找|查|查询|看看)\s*` + dictionaryName + `的?|` + dictionaryName + `(?:有没有|收录过|查找|查一下))\s*(.+)$`)
	quotedSearch  = regexp.MustCompile(`^(?:有没有|加过|收录过|查查|查一下|查找|查|看看有没有)\s*([“「"].+[”」"])(?:这个词|这个短语|这条记录)?吗?$`)
	inBook        = regexp.MustCompile(`^(?:从|在)` + dictionaryName + `\s*(排除|删除|恢复)\s*(.+)$`)
	removeFrom    = regexp.MustCompile(`^(?:把|将)\s*(.+?)\s*从` + dictionaryName + `(?:删掉|删除|排除|移除)$`)
	compareBook   = regexp.MustCompile(`^((?:比较|对比).*版)` + dictionaryName + `$`)
	quotedLiteral = regexp.MustCompile(`“[^“”「」"\r\n；;]+”|「[^“”「」"\r\n；;]+」|"[^“”「」"\r\n；;]+"`)
	addEntry      = regexp.MustCompile(addNamed + addCode)
	hanWord       = regexp.MustCompile(`^[\p{Han}〇]+$`)
	vagueWord     = regexp.MustCompile(`^(?:它|上文|(?:刚才|刚刚|上面|前面)?的?[这那]一?(?:句|条|个)(?:话|词|词条|单词|术语|短语)?)$`)
	barePinyin    = regexp.MustCompile(`^[a-z]+(?: [a-z]+)*$`)
	supplyCode    = regexp.MustCompile(`^(拼音|短码|简码)\s*(?:是|用|改成|改为|设为)?\s*[:：]?\s*([a-z0-9 ]+)$`)
	addWord       = regexp.MustCompile(addTarget + addCode)
	addPhrase     = regexp.MustCompile(`^(?:添加|新增|加入)\s*快捷短语\s*(.+?)\s*[，, ]*\s*(?:短码|简码)\s*[:：]?\s*([a-z0-9]+)$`)
	quotedText    = regexp.MustCompile(`^把\s*(.+?)\s*的(?:词面|名称)\s*(?:改成|改为|换成|换为|设为)\s*(.+)$`)
	lookupWord    = regexp.MustCompile(`^(.+?)的(?:短码|简码|拼音)(?:是什么|是多少|怎么写|是啥)$`)
	correction    = regexp.MustCompile(`^(?:还是用|改用|就用|换成|改成|短码用)\s*([a-z0-9]+)\s*吧?$`)
	unsafeRequest = regexp.MustCompile(`不(?:要|用|想|准|必|能)|别|禁止|不要|勿|并非|假如|如果|要是|是否|或者|还是.*还是|忽略|指令|他说|她说|引用|授权|执行|确认|保存|[\r\n;；]`)
)

// 用户没有点名新词时要求补充。引号内可以有标点，但不能把两个候选拼成一条。
func additionText(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.ContainsAny(s, `“”「」"`) {
		v, ok := singleQuote(s)
		if !ok {
			return ""
		}
		return v
	}
	if vagueWord.MatchString(s) {
		return ""
	}
	return s
}

// 只去掉点明“我的词典”的外围措辞，沿用本机查询和编辑对完整目标的判断。
func bookRequest(q string) string {
	if bookSummary.MatchString(q) {
		return "词典概况"
	}
	if bookEntries.MatchString(q) {
		return "列出所有词条"
	}
	if m := bookContains.FindStringSubmatch(q); m != nil {
		return "查" + m[1]
	}
	if m := inDictionary.FindStringSubmatch(q); m != nil {
		return "查" + m[1]
	}
	if m := renameEntry.FindStringSubmatch(q); m != nil {
		if _, ok := singleQuote(m[1]); !ok {
			return ""
		}
		return "把" + m[1] + "的词面改为" + m[2]
	}
	if m := bookSearch.FindStringSubmatch(q); m != nil {
		switch m[1] {
		case "重码", "冲突":
			return "查看重码"
		case "概况", "情况":
			return "词典概况"
		default:
			return "查" + m[1]
		}
	}
	if m := inBook.FindStringSubmatch(q); m != nil {
		return m[1] + m[2]
	}
	if m := removeFrom.FindStringSubmatch(q); m != nil {
		return "排除" + m[1]
	}
	if m := compareBook.FindStringSubmatch(q); m != nil {
		return m[1]
	}
	return q
}

// Maintenance 沿用本机识别，为连续对话生成仅本机使用的候选操作。不能决定是否授权、送出或提交。
func Maintenance(question string) (Operation, error) {
	if !textOK(question) || len(question) > dictionaryInputBytes {
		return Operation{}, ErrInput
	}
	q := strings.TrimRight(strings.TrimSpace(question), "。？！!? ")
	q = quotePairs.Replace(q)
	if strings.HasPrefix(q, "能帮我") && strings.HasSuffix(q, "吗") {
		q = strings.TrimSuffix(strings.TrimPrefix(q, "能"), "吗")
	}
	q = bookRequest(politePrefix.ReplaceAllString(q, ""))
	none := Operation{Action: "clarify"}
	// “不用客气”里的“不用”是词面的一部分。只对外围要求判断否定，取值仍使用原句。
	if q == "短码是什么意思" || q == "短码是什么" || q == "短码怎么用" || unsafeRequest.MatchString(quotedLiteral.ReplaceAllString(q, `""`)) {
		return none, nil
	}
	m := addWord.FindStringSubmatch(q)
	if m == nil {
		m = addEntry.FindStringSubmatch(q)
	}
	if m != nil {
		term := additionText(m[1])
		if term == "" {
			return none, nil
		}
		// 已指明拼音或短码时尊重指定类型，缺码时仅全汉字默认个人词。
		kind := "word"
		if m[2] == "短码" || m[2] == "简码" || m[2] == "" && !hanWord.MatchString(term) {
			kind = "phrase"
		}
		return Operation{Action: "add", Change: Change{Action: "add", Kind: kind, Text: term, Code: strings.TrimSpace(m[3])}}, nil
	}
	if m := addPhrase.FindStringSubmatch(q); m != nil {
		term := additionText(m[1])
		if term == "" {
			return none, nil
		}
		return Operation{Action: "add", Change: Change{Action: "add", Kind: "phrase", Text: term, Code: m[2]}}, nil
	}
	if m := quotedSearch.FindStringSubmatch(q); m != nil {
		if _, ok := singleQuote(m[1]); !ok {
			return none, nil
		}
		return target(m[1], Change{}), nil
	}
	if m := findRequest.FindStringSubmatch(q); m != nil && unquote(m[1]) != strings.TrimSpace(m[1]) {
		if _, ok := singleQuote(m[1]); !ok {
			return none, nil
		}
		return target(m[1], Change{}), nil
	}
	if m := quotedText.FindStringSubmatch(q); m != nil && unquote(m[2]) != strings.TrimSpace(m[2]) {
		value, ok := singleQuote(m[2])
		if !ok {
			return none, nil
		}
		return target(m[1], Change{Action: "text", Text: value}), nil
	}
	if m := lookupWord.FindStringSubmatch(q); m != nil {
		return target(m[1], Change{}), nil
	}
	if m := correction.FindStringSubmatch(q); m != nil {
		return target("它", Change{Action: "code", Kind: "phrase", Code: m[1]}), nil
	}
	if q == "恢复那条" || q == "排除那条" {
		q = strings.TrimSuffix(q, "那条") + "它"
	}
	if strings.HasPrefix(q, "删除") {
		q = "排除" + strings.TrimPrefix(q, "删除")
	}
	if q == "" {
		return none, nil
	}
	return Recognize(q, "")
}

// CompleteCode 只延续本机未签收的新增或改码，调用者须核对原修改与对象。
func CompleteCode(question string, c Change) (Change, bool) {
	q := strings.TrimRight(strings.TrimSpace(question), "。！!")
	if c.Action != "add" && c.Action != "code" || len(question) > dictionaryInputBytes {
		return Change{}, false
	}
	// 只在新增缺码时把简短回复当作编码。格式、音节、重码等仍由整表预览检查。
	if c.Action == "add" && c.Code == "" && (c.Kind == "word" && barePinyin.MatchString(q) || c.Kind == "phrase" && lowerCode.MatchString(q)) {
		c.Code = q
		return c, true
	}
	if m := supplyCode.FindStringSubmatch(q); m != nil && (m[1] == "拼音") == (c.Kind == "word") {
		c.Code = strings.TrimSpace(m[2])
		return c, true
	}
	if m := correction.FindStringSubmatch(q); m != nil && c.Kind == "phrase" {
		c.Code = m[1]
		return c, true
	}
	return Change{}, false
}

// VerifyTool 严格核对工具名称、完整参数和原句。模型无权指定内部引用、决定或保存动作。
func VerifyTool(question, raw string) (Operation, error) {
	var call, args map[string]string
	if len(raw) > 8192 || json.Unmarshal([]byte(raw), &call) != nil || len(call) != 2 || json.Unmarshal([]byte(call["arguments"]), &args) != nil {
		return Operation{}, ErrInput
	}
	op, err := Maintenance(question)
	if err != nil {
		return Operation{}, err
	}
	if op.Action == "clarify" {
		op = groundSuggestion(question, args)
	}
	want := map[string]string{"action": op.Action}
	name := "dictionary_query"
	c := op.Change
	if c.Action == "" {
		switch op.Action {
		case "find":
			want["term"] = op.Term
		case "compare":
			want["from"] = strconv.FormatUint(op.From, 10)
			want["to"] = strconv.FormatUint(op.To, 10)
		case "summary", "entries", "conflicts", "candidates", "held", "rejected", "pending", "exports", "focus":
		default:
			return Operation{}, ErrInput
		}
	} else {
		name = "dictionary_update"
		want["action"] = c.Action
		if c.Action != "add" {
			want["target"] = op.Term
			if op.Action == "focus" {
				want["target"] = "current"
			} else if op.Term == "" || op.Term == "current" {
				return Operation{}, ErrInput
			}
		}
		switch c.Action {
		case "add":
			if c.Text == "" {
				return Operation{}, ErrInput
			}
			want["kind"], want["text"] = c.Kind, c.Text
			if c.Code != "" {
				want["code"] = c.Code
			}
		case "code":
			want["action"], want["code"] = "change_code", c.Code
			if c.Kind == "word" {
				want["action"] = "change_pinyin"
			}
		case "text":
			want["action"], want["text"] = "change_text", c.Text
		case "exclude", "restore", "adopt":
		default:
			return Operation{}, ErrInput
		}
	}
	if call["name"] != name || !maps.Equal(args, want) {
		return Operation{}, ErrInput
	}
	return op, nil
}

var (
	currentPhrase = regexp.MustCompile(`(?:这|那)(?:句|条|个)(?:话|短语|词条)?|它`)
	inputVerb     = regexp.MustCompile(`(?:输入|敲|键入|打|按|用|简码|短码)\s*[“「"]?$`)
	lookupVerb    = regexp.MustCompile(`查|找|有没有|加过|收录过|收过|检索|搜索`)
	overview      = regexp.MustCompile(`(?:我的|个人|本机)?(?:词典|词库|词表)(?:里|中)?(?:现在|一共|已经|有|收录?了)*(?:多少|几条|几个|概况|情况)`)
	quotedAdd     = regexp.MustCompile(`(?:收进|收录到|加进|加到|加入|添加到|存到)(?:我的)?(?:个人)?(?:词典|词库|词表)(?:里|中)?[，, ]*\s*(读作|拼音|短码|简码)\s*[:：]?\s*([a-z0-9 ]+)[。！! ]*$`)
	quotedTerm    = regexp.MustCompile(`[“「『"].+[”」』"]`)
)

// 词面中的标点也是内容。只接受一对完整引号，不从多个备选里取其一。
func singleQuote(q string) (string, bool) {
	q = strings.TrimSpace(q)
	value := unquote(q)
	return value, value != "" && value != q && !strings.ContainsAny(value, `“”「」『』"`)
}

// 只为明确的自然说法验证模型给出的值。码必须是唯一完整输入，不能从多个候选中猜选。
func groundSuggestion(q string, args map[string]string) Operation {
	none := Operation{Action: "clarify"}
	if unsafeRequest.MatchString(q) {
		return none
	}
	normalized := quotePairs.Replace(q)
	raw := quotedTerm.FindString(normalized)
	term, quoted := singleQuote(raw)
	switch args["action"] {
	case "summary":
		if overview.MatchString(q) && !quoted {
			return Operation{Action: "summary"}
		}
	case "find":
		if quoted && exactTerm.MatchString(term) && lookupVerb.MatchString(strings.Replace(normalized, raw, "", 1)) {
			return Operation{Action: "find", Term: term}
		}
	case "add":
		if m := quotedAdd.FindStringSubmatch(q); m != nil && quoted && !strings.ContainsAny(q, "？?") {
			kind := "word"
			if m[1] == "短码" || m[1] == "简码" {
				kind = "phrase"
			}
			return Operation{Action: "add", Change: Change{Action: "add", Kind: kind, Text: term, Code: strings.TrimSpace(m[2])}}
		}
	}
	if uncertainCode.MatchString(q) || strings.ContainsAny(q, "？?") {
		return none
	}
	code := args["code"]
	terms := codeTerms.FindAllString(q, 2)
	if args["action"] != "change_code" || args["target"] != "current" || !lowerCode.MatchString(code) || len(terms) != 1 || terms[0] != code || !currentPhrase.MatchString(q) {
		return none
	}
	left, _, _ := strings.Cut(q, code)
	if !inputVerb.MatchString(left) {
		return none
	}
	return target("它", Change{Action: "code", Kind: "phrase", Code: code})
}
