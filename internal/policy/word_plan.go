package policy

import (
	"encoding/json/v2"
	"strconv"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

// Fragment 是本批拟使用的一个数据字段，没有文件名、选择号或授权号。
type Fragment struct {
	// Ref 按原件顺序从 s1 开始。
	Ref string `json:"ref"`
	// Field 仅限 title 或 tag。
	Field string `json:"field"`
	// Text 必须与所引字段逐字节相同。
	Text string `json:"text"`
}

// WordTemplate 在内存中保留 distill 给出的核对依据。反序列化的内容不能作为模板依据。
type WordTemplate struct {
	// Purpose 是用户核对的唯一用途。
	Purpose string `json:"purpose"`
	// Step 区分词条建议与其他处理。
	Step string `json:"step"`
	// Version 随固定模板变更。
	Version string `json:"version"`
	// Instruction 是与数据分开的完整静态指令。
	Instruction string `json:"instruction"`
	original    string
}

// FixedWordTemplate 由模板所有者直接建立，不接受外来摘要。
func FixedWordTemplate(purpose, step, version, instruction string) WordTemplate {
	t := WordTemplate{Purpose: purpose, Step: step, Version: version, Instruction: instruction}
	t.original = t.digest()
	return t
}

func (t WordTemplate) digest() string {
	b, err := json.Marshal(t)
	if err != nil || t.Purpose == "" || t.Step == "" || t.Version == "" || t.Instruction == "" {
		return ""
	}
	return sum(b)
}

// NotePart 只由 library 从固定版本提供。ProveNote 返回后不保留原文。
type NotePart struct {
	// Read 绑定本次字段选择和词条用途许可。
	Read Access
	// Version 绑定库、文件、整版和原文字节区间。
	Version string
	// Text 来自相同区间，不信任请求方自报的摘要。
	Text string
}

type partProof struct {
	read    Access
	version string
	text    string
	record  string
}

// NoteProof 只在原调用方持有文件期间有效，不能保存到授权记录。
type NoteProof struct {
	pin       *local.PinnedMarkdown
	directory Access
	version   string
	parts     []partProof
}

// ProveNote 冻结原件提供的有序字段。选择号另含位置和连续性，不能用稳定版本替代。
func ProveNote(pin *local.PinnedMarkdown, dir Access, parts []NotePart) (NoteProof, error) {
	version := pin.Version(dir.Record)
	if len(parts) == 0 || len(parts) > 65 || dir.Action != Read || dir.Source != "markdown" || dir.Collection != "vault" || dir.Grant == "" || dir.Record == "" || version == "" {
		return NoteProof{}, ErrDenied
	}
	n := NoteProof{pin: pin, directory: dir, version: version}
	seen := make(map[string]bool)
	for i, f := range parts {
		r := f.Read
		if r.Action != Read || r.Source != "ime-note" || r.Collection != "tag" && (r.Collection != "title" || i != 0) ||
			r.Grant == "" || !versionPattern.MatchString(r.Record) || seen[r.Record] || !versionPattern.MatchString(f.Version) || f.Text == "" {
			return NoteProof{}, ErrDenied
		}
		seen[r.Record] = true
		text := sum([]byte(f.Text))
		b, err := json.Marshal([]string{version, dir.Record, dir.Grant, r.Collection, r.Record, r.Grant, f.Version, text})
		if err != nil {
			return NoteProof{}, ErrDenied
		}
		n.parts = append(n.parts, partProof{read: r, version: f.Version, text: text, record: sum(b)})
	}
	return n, nil
}

// WordPlan 是已对照本批数据的临时依据。核对范围不代表授权。
type WordPlan struct {
	note      NoteProof
	template  string
	step      string
	recipient string
}

// Bind 逐项核对真正预览的字节和模板。接收方摘要必须由 model 从生效设置生成。
func (n NoteProof) Bind(fields []Fragment, t WordTemplate, recipient string) (WordPlan, error) {
	if len(n.parts) == 0 || len(fields) != len(n.parts) || t.original == "" || t.digest() != t.original || !versionPattern.MatchString(recipient) {
		return WordPlan{}, ErrDenied
	}
	for i, f := range fields {
		part := n.parts[i]
		if f.Ref != "s"+strconv.Itoa(i+1) || f.Field != part.read.Collection || sum([]byte(f.Text)) != part.text {
			return WordPlan{}, ErrDenied
		}
	}
	return WordPlan{note: n, template: t.original, step: t.Step, recipient: recipient}, nil
}

// Digest 固定本机模拟用途、顺序、接收方和选项。未给重试或备用留出范围。
func (p WordPlan) Digest() string {
	if len(p.note.parts) == 0 {
		return ""
	}
	return wordScope(p.template, p.recipient, p.records())
}

// Evidence 按批准顺序返回不随授权和路径变化的版本，供检查未决重叠。它不能代替当前读权。
func (p WordPlan) Evidence() []string {
	versions := make([]string, len(p.note.parts))
	for i, part := range p.note.parts {
		versions[i] = part.version
	}
	return versions
}

func (p WordPlan) records() []string {
	records := make([]string, 0, len(p.note.parts))
	for _, part := range p.note.parts {
		records = append(records, part.record)
	}
	return records
}

func wordScope(template, recipient string, records []string) string {
	raw, err := json.Marshal(append([]string{"dictionary-preview-v1", template, recipient}, records...))
	if err != nil {
		return ""
	}
	return sum(raw)
}

// Valid 在同一策略状态下分别核对目录读权和每一项用途，并在交接点复核原件。
func (p WordPlan) Valid(s Status) bool {
	check := func(a Access) bool { return a.Grant != "" && s.ReadGrant(a.Source, a.Collection, a.Record) == a.Grant }
	if !check(p.note.directory) || len(p.note.parts) == 0 {
		return false
	}
	for _, part := range p.note.parts {
		if !check(part.read) {
			return false
		}
	}
	return p.note.current()
}

func (n NoteProof) current() bool {
	return n.version != "" && n.pin.Version(n.directory.Record) == n.version
}
