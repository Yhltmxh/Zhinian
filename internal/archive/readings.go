package archive

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"maps"
	"strings"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// Readings 仅在本机本轮获准阅读的范围内交给导航模块，不是导入证据或外发材料。
type Readings struct {
	// Root 用于将选择限定在本次挂载的资料库。
	Root string `json:"-"`
	// Set 包含本次检查的磁盘文本。页面只能取得用户选中的单个文件。
	Set local.MarkdownSet `json:"-"`
	// Marks 与 Set.Files 逐个对应，未关联的文件也要保护。
	Marks []ReadingMark `json:"-"`
	// Missing 是本轮未核实为可读 Markdown 的发布数，不表示已删除。
	Missing int `json:"-"`
}

// ReadingMark 标明文件与当时发布回执的关系，不使用文件内容推断授权。
type ReadingMark struct {
	// Scope 仅当回执、当前位置身份及版本线索不冲突时提供给应用层，原话仍需单独读权。
	Scope string
	// Previous 是已确认移动的文件首次发布时的路径。
	Previous string
	// Protection 非空表示这份阅读版已持续保护或没有可核实的归属。
	Protection string
	// Issue 指示版本线索被修改、复制或无法确认。
	Issue string
}

// Readings 在单独的资料库阅读许可下对照发布基线，只在私有区登记持续保护。
func (a *Archive) Readings(ctx context.Context, grant string) (Readings, error) {
	if !a.policy.BoundTo(a.data) {
		return Readings{}, policy.ErrDenied
	}
	sources, err := a.data.OpenSources("", false)
	if err != nil {
		return Readings{}, ErrUnverified
	}
	want := policy.Access{Action: policy.Read, Source: "markdown", Collection: "sources", Record: sources.Identity(), Grant: grant}
	scan, done, err := a.policy.BeginScan(ctx, want)
	if err != nil {
		return Readings{}, err
	}
	defer done()
	history, rev, err := a.loadReadings(want.Record)
	if err != nil {
		return Readings{}, err
	}
	published, err := sources.Publications(scan)
	if err != nil {
		return Readings{}, readingError(scan, err)
	}
	set, err := sources.Markdown(scan)
	if err != nil {
		return Readings{}, readingError(scan, err)
	}
	out := Readings{Root: want.Record, Set: set}
	before := maps.Clone(history.Protected)
	if rev == 0 {
		history.unknown(published)
	}
	if err = out.associate(published, history.Protected); err != nil {
		return Readings{}, err
	}
	var body []byte
	if !maps.Equal(before, history.Protected) {
		body, err = json.Marshal(history, json.Deterministic(true))
		if err != nil {
			return Readings{}, ErrUnverified
		}
		if len(body) > local.SnapshotLimit {
			return Readings{}, local.ErrScanLimit
		}
	}
	unlock, err := a.acquire(scan, want)
	if err != nil {
		return Readings{}, err
	}
	defer unlock()
	if _, err := a.data.OpenSources("", false); err != nil {
		return Readings{}, ErrUnverified
	}
	if body != nil {
		if _, err := a.data.SaveSnapshot("readings", "L"+want.Record, rev, body); err != nil {
			return Readings{}, ErrUnverified
		}
	} else if !a.currentReadings(want.Record, rev) {
		return Readings{}, ErrUnverified
	}
	if err := scan.Err(); err != nil {
		return Readings{}, err
	}
	return out, nil
}

func readingError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, local.ErrScanLimit) {
		return local.ErrScanLimit
	}
	return ErrUnverified
}

// 首次登记时可能已经有早期版本的发布回执，或整份保护表曾被移走。
// 这些回执不能证明保护历史连续，必须先把旧版本按未知保护，再发布新文件。
func (h readingHistory) unknown(published []local.Published) {
	for _, p := range published {
		h.Protected[p.Create.Record] = "unknown"
	}
}

// 调用者在发布前持提交锁。只在保护表不存在时初始化。旧版本按未知保护不影响新发布。
func (a *Archive) beginReadings(ctx context.Context, s *local.Sources) error {
	h, rev, err := a.loadReadings(s.Identity())
	if err != nil || rev != 0 {
		return err
	}
	earlier, err := s.Publications(ctx)
	if err != nil {
		return ErrUnverified
	}
	h.unknown(earlier)
	body, err := json.Marshal(h, json.Deterministic(true))
	if err != nil || ctx.Err() != nil {
		return ErrUnverified
	}
	if _, err = a.data.SaveSnapshot("readings", "L"+s.Identity(), 0, body); err != nil {
		return ErrUnverified
	}
	return nil
}

// 每个版本的保护只增不减。路径和原始基线以当时发布回执为准，不从阅读版反推。
type readingHistory struct {
	// Schema 仅识别已知的保护记录。
	Schema int `json:"schema"`
	// Root 与本次实际资料库一致。
	Root string `json:"root"`
	// Protected 按当时获准的版本范围保存首次确认的保护原因。
	Protected map[string]string `json:"protected"`
}

func (a *Archive) loadReadings(root string) (readingHistory, uint64, error) {
	s, err := a.data.ReadSnapshot("readings", "L"+root)
	if errors.Is(err, fs.ErrNotExist) {
		return readingHistory{Schema: 1, Root: root, Protected: map[string]string{}}, 0, nil
	}
	var h readingHistory
	if err != nil || json.Unmarshal(s.Body, &h, json.RejectUnknownMembers(true)) != nil || h.Schema != 1 || h.Root != root || h.Protected == nil {
		return readingHistory{}, 0, ErrUnverified
	}
	for key, reason := range h.Protected {
		if !hashID.MatchString(key) || reason != "edited" && reason != "missing" && reason != "identity" && reason != "unknown" {
			return readingHistory{}, 0, ErrUnverified
		}
	}
	return h, s.Revision, nil
}

// 交付没有变化的报告前也要确认没有另一轮检查先登记了人工保护。
func (a *Archive) currentReadings(root string, rev uint64) bool {
	s, err := a.data.ReadSnapshot("readings", "L"+root)
	return err == nil && s.Revision == rev || errors.Is(err, fs.ErrNotExist) && rev == 0
}

// 只比较阅读版开头的明确版本行。它可以否定或提示关联，不能证明文件身份。
// 不在消息围栏、批注或任意位置搜索相似字样。
func readingHint(text string) string {
	_, text, ok := local.SplitMarkdownHeader(text)
	if !ok {
		return ""
	}
	// 只允许头部先有少量空白。不能到消息里寻找一个碰巧相似的头。
	text = text[:min(len(text), 64<<10)]
	text = strings.TrimLeft(text, " \t\r\n")
	var ref Ref
	for i := range 7 {
		line, rest, _ := strings.Cut(text, "\n")
		line = strings.TrimSuffix(line, "\r")
		text = rest
		switch i {
		case 0:
			if !strings.HasPrefix(line, "# ") {
				return ""
			}
		case 2:
			if !strings.HasPrefix(line, "原始对话 · ") {
				return ""
			}
		case 4:
			id, _, ok := strings.Cut(line, " · ")
			if !ok || !strings.HasPrefix(id, "会话 ") {
				return ""
			}
			ref.ID = strings.TrimPrefix(id, "会话 ")
		case 6:
			if !strings.HasPrefix(line, "原文版本 ") {
				return ""
			}
			ref.Version = strings.TrimPrefix(line, "原文版本 ")
		}
	}
	return ref.Scope()
}

// 先按实际文件身份找发布回执，再检查编号。旧位置出现的副本不能继承原件的授权关联。
// 身份中断或已变更的文件即使改回原字节也不得自动代替导入证据。
func (r *Readings) associate(published []local.Published, protected map[string]string) error {
	byFile := make(map[string]local.Published, len(published))
	waiting := make(map[string]bool, len(published))
	locations := make(map[string]bool, len(published))
	originals := make(map[string]string, len(published))
	for _, p := range published {
		if _, known := byFile[p.File.Identity]; known || waiting[p.Create.Record] || locations[p.Create.Path] {
			return ErrUnverified
		}
		byFile[p.File.Identity] = p
		waiting[p.Create.Record] = true
		locations[p.Create.Path] = true
		originals[p.File.Digest] = p.Create.Record
	}
	hints := make([]string, len(r.Set.Files))
	count := make(map[string]int)
	for i, f := range r.Set.Files {
		hints[i] = readingHint(f.Text)
		// 第一版没有独立版本行。整份发布字节完全相同可以提示副本，仍不能证明身份。
		if hints[i] == "" {
			hints[i] = originals[f.Base.Digest]
		}
		if hints[i] != "" {
			count[hints[i]]++
		}
	}
	for i, f := range r.Set.Files {
		m := ReadingMark{Protection: "unknown"}
		hint := hints[i]
		p, known := byFile[f.Base.Identity]
		if !known {
			switch {
			case hint != "" && count[hint] > 1:
				m.Issue = "duplicate"
			case hint != "" || locations[f.Path]:
				m.Issue = "uncertain"
			}
			r.Marks = append(r.Marks, m)
			continue
		}
		scope := p.Create.Record
		delete(waiting, scope)
		if f.Path != p.Create.Path {
			m.Previous = p.Create.Path
		}
		edited := f.Base.Digest != p.File.Digest
		switch {
		case count[scope] > 1:
			m.Issue = "duplicate"
		case hint != scope && (edited || hint != ""):
			m.Issue = "identity"
		default:
			m.Scope = scope
		}
		if protected[scope] == "" {
			switch {
			case edited:
				protected[scope] = "edited"
			case m.Issue != "":
				protected[scope] = "identity"
			}
		}
		m.Protection = protected[scope]
		r.Marks = append(r.Marks, m)
	}
	r.Missing = len(waiting)
	for _, item := range published {
		scope := item.Create.Record
		if !waiting[scope] {
			continue
		}
		// 对话.md 是首份阅读版的共同文件名。失联回执仍用于排除歧义，
		// 不能让原来无法确定的链接突然改指另一份可读对话。
		r.Set.Unavailable = append(r.Set.Unavailable, item.Create.Path)
		if protected[scope] == "" {
			protected[scope] = "missing"
		}
	}
	return nil
}
