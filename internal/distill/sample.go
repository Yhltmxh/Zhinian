// Package distill 按获准的归档证据安排选样，按笔记字段核实词条出处并保存合格结果。不负责对外传输或批准。
package distill

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Yhltmxh/Zhinian/internal/archive"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ErrSelection 表示选择参数无效、重复或包含不合格条目，不能悄悄换入其他版本。
var ErrSelection = errors.New("样本范围需要重新核对")

// Options 只影响本次本机圈选和推荐，领域优先级不授予读取或外发权。
type Options struct {
	// Mode 区分新推荐和原样复核手选清单，空的手选清单永远不回填。
	Mode string `json:"mode"`
	// Count 是推荐的不同会话上限，手选可以少于或多于这个数。
	Count int `json:"count"`
	// After 为起始日，包含当天，使用会话开始时间原时区。
	After string `json:"after"`
	// Before 为结束日，包含当天。时间不明的会话不参加日期筛选。
	Before string `json:"before"`
	// Project 是优先采用手动分类的项目指纹，不能按名称圈选。
	Project string `json:"project"`
	// Conversation 限定单个已读会话的可读版本。
	Conversation string `json:"conversation"`
	// Keyword 在标题及已选路径中查找，命中时优先考虑。
	Keyword string `json:"keyword"`
	// Priority 为本次要优先考虑的手动领域。
	Priority string `json:"priority"`
	// Excluded 按会话临时排除全部版本，不改变持久限制。
	Excluded []string `json:"excluded"`
	// Selected 必须来自确切的归档版本，不接受来自页面的步骤或正文。
	Selected []Pick `json:"selected"`
}

// Pick 指定一个确切版本和目标层级。
type Pick struct {
	// ID 是带策略身份的归档选择号。
	ID string `json:"id"`
	// Level 为 2 会话摘要或 3 主题建议，留在原文层的会话不参与本批。
	Level int `json:"level"`
}

// Row 只含核对候选所需的原文标识和本地特征，不持有消息文本。
type Row struct {
	// ID 也可在归档页定位原文。
	ID string `json:"id"`
	// Ref 明确区分同一会话的新旧版本。
	Ref archive.Ref `json:"ref"`
	// Title 沿用本次导出标题。
	Title string `json:"title"`
	// Created 是来源确认的会话开始时间，允许缺失。
	Created string `json:"created"`
	// SourceProject 为独立保存的原始项目名。
	SourceProject string `json:"sourceProject"`
	// SourceID 单独区分同名不同键的原项目，手动归类后仍可核对拒绝规则范围。
	SourceID string `json:"sourceId"`
	// Project 标识本次圈选的有效项目，空值表示未归类。
	Project string `json:"project"`
	// Category 是当前用户明确设置的手动归属。
	Category archive.Category `json:"category"`
	// State 是 ready、only、unknown、branch、excluded 或 outside。
	State string `json:"state"`
	// Characters 只统计合格路径的原话字数，未参加初筛时为零。
	Characters int `json:"characters"`
	// Hit 表示关键词在标题或当前路径出现。
	Hit bool `json:"hit"`
	// Level 表示当前停留在原文层或本次选定的目标，不能当作已有结果。
	Level int `json:"level"`
}

// Item 固定本次拟处理的路径、原始版本和目标步骤，无正文与执行权限。
type Item struct {
	// Pick 对应一条被实际纳入的选择。
	Pick
	// Ref 同时绑定来源、会话、版本和消息树。
	Ref archive.Ref `json:"ref"`
	// Path 是此版本所选消息顺序的指纹。
	Path string `json:"path"`
	// Step 为 summary 或 topic，表示本次目标。
	Step string `json:"step"`
}

// Sample 是一次本地选样的结果。摘要不能用作报价、批准或已签收任务。
type Sample struct {
	// Head 对应选样时的许可、分类和拒绝规则。
	Head policy.Head `json:"head"`
	// Rows 供核对当前可读版本，包括不能参加选样的项。
	Rows []Row `json:"rows"`
	// Items 按选择号排序，仅包括本批确切目标。
	Items []Item `json:"items"`
	// Digest 绑定 Head 和 Items，不受未选记录及列表排序影响。未选时为空。
	Digest string `json:"digest"`
}

// Sampler 逐项消费同一权限修订的可读证据，避免把完整消息树集中放进内存。
type Sampler struct {
	status   policy.Status
	options  Options
	excluded map[string]bool
	levels   map[string]int
	seen     map[string]bool
	entries  []candidate
}

type candidate struct {
	row       Row
	path      string
	priority  int
	relevance int
	created   time.Time
}

var fingerprint = regexp.MustCompile(`^[a-f0-9]{64}$`)
var conversation = regexp.MustCompile(`^C[a-f0-9]{64}$`)

func validDay(day string) bool {
	if day == "" {
		return true
	}
	_, err := time.Parse(time.DateOnly, day)
	return err == nil
}

func label(s string) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= 128 && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

// NewSampler 校验一次圈选的参数，调用者须在提交结果前重新核对策略修订。
func NewSampler(status policy.Status, o Options) (*Sampler, error) {
	if !fingerprint.MatchString(status.Head.Identity) || o.Mode != "recommend" && o.Mode != "manual" || o.Mode == "recommend" && len(o.Selected) > 0 ||
		o.Count < 1 || o.Count > 1000 || len(o.Selected) > 1000 || len(o.Excluded) > 1000 || !label(o.Priority) || !label(o.Keyword) ||
		!validDay(o.After) || !validDay(o.Before) || o.Before != "" && o.After > o.Before ||
		o.Project != "" && !fingerprint.MatchString(o.Project) || o.Conversation != "" && !conversation.MatchString(o.Conversation) {
		return nil, ErrSelection
	}
	s := &Sampler{status: status, options: o, excluded: map[string]bool{}, levels: map[string]int{}, seen: map[string]bool{}}
	for _, id := range o.Excluded {
		if !conversation.MatchString(id) || s.excluded[id] {
			return nil, ErrSelection
		}
		s.excluded[id] = true
	}
	for _, p := range o.Selected {
		if !fingerprint.MatchString(p.ID) || p.Level != 2 && p.Level != 3 || s.levels[p.ID] != 0 {
			return nil, ErrSelection
		}
		s.levels[p.ID] = p.Level
	}
	s.options.Keyword = strings.ToLower(o.Keyword)
	return s, nil
}

// Add 仅接收由 archive.Grouped 核实的版本和归属，先查拒绝规则再查看关键词。
func (s *Sampler) Add(id string, g archive.Grouped) error {
	if !fingerprint.MatchString(id) || s.seen[id] || g.Group.Conversation != g.Ref.ID || g.Group.Source != g.Ref.Source || g.Group.Collection != g.Ref.Collection || g.Ref.Scope() == "" {
		return ErrSelection
	}
	s.seen[id] = true
	r := Row{ID: id, Ref: g.Ref, Title: g.Input.Title, Created: g.Input.Created, SourceProject: g.Input.ProjectName, SourceID: g.Group.Project,
		Project: cmp.Or(g.Group.Manual, g.Group.Project), Category: g.Category, Level: 1}
	r.State = s.status.Exclusion(g.Group)
	if r.State == "" && s.excluded[g.Ref.ID] {
		r.State = "excluded"
	}
	if r.State == "" && !s.options.matches(r) {
		r.State = "outside"
	}
	if r.State != "" {
		s.entries = append(s.entries, candidate{row: r})
		return nil
	}
	path := g.Input.Selected()
	if len(path) == 0 {
		r.State = "branch"
		s.entries = append(s.entries, candidate{row: r})
		return nil
	}
	r.State = "ready"
	c := s.options.measure(r, path)
	s.entries = append(s.entries, c)
	return nil
}

func (o Options) matches(r Row) bool {
	if o.Conversation != "" && o.Conversation != r.Ref.ID || o.Project != "" && o.Project != r.Project {
		return false
	}
	if o.After == "" && o.Before == "" {
		return true
	}
	if len(r.Created) < 10 {
		return false
	}
	day := r.Created[:10]
	return day >= o.After && (o.Before == "" || day <= o.Before)
}

// 优先领域和明确关键词先于通用标题线索。正文只看当前路径，旁支不影响推荐。
// 原文版本已覆盖树与消息字节，另按在树中的位置固定这次真正选定的路径。
func (o Options) measure(r Row, path []archive.Message) candidate {
	c := candidate{}
	if o.Priority != "" && o.Priority == r.Category.Domain {
		c.priority = 1
	}
	title := strings.ToLower(r.Title)
	if o.Keyword != "" && strings.Contains(title, o.Keyword) {
		r.Hit = true
		c.relevance = 4
	}
	for _, word := range []string{"排错", "排查", "故障", "决策", "方案", "复盘", "设计", "debug", "troubleshoot"} {
		if strings.Contains(title, word) {
			c.relevance++
			break
		}
	}
	positions := make([]int, len(path))
	for i, m := range path {
		positions[i] = m.Position
		r.Characters += utf8.RuneCountInString(m.Text)
		if !r.Hit && o.Keyword != "" && strings.Contains(strings.ToLower(m.Text), o.Keyword) {
			r.Hit = true
			c.relevance += 2
		}
	}
	c.created, _ = time.Parse(time.RFC3339Nano, r.Created)
	c.row = r
	// 位置是有界整数列表，编码不依赖 map 顺序或分隔符约定。
	data, _ := json.Marshal(positions)
	c.path = hash("path-v1\x00"+r.Ref.Version+"\x00", data)
	return c
}

func hash(prefix string, data []byte) string {
	h := sha256.New()
	h.Write([]byte(prefix))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

func compare(a, b candidate) int {
	if (a.row.State == "ready") != (b.row.State == "ready") {
		if a.row.State == "ready" {
			return -1
		}
		return 1
	}
	return cmp.Or(cmp.Compare(b.priority, a.priority), cmp.Compare(b.relevance, a.relevance), b.created.Compare(a.created),
		cmp.Compare(b.row.Characters, a.row.Characters), cmp.Compare(a.row.ID, b.row.ID))
}

// Finish 只对合格版本排序，拒绝夹带、重复选择同一会话或指定未知步骤。
func (s *Sampler) Finish() (Sample, error) {
	slices.SortFunc(s.entries, compare)
	result := Sample{Head: s.status.Head, Rows: make([]Row, 0, len(s.entries))}
	seen := map[string]bool{}
	for _, c := range s.entries {
		r := c.row
		level := s.levels[r.ID]
		if s.options.Mode == "recommend" && r.State == "ready" && len(result.Items) < s.options.Count && !seen[r.Ref.ID] {
			level = 2
		}
		if level != 0 {
			if r.State != "ready" || seen[r.Ref.ID] {
				return Sample{}, ErrSelection
			}
			seen[r.Ref.ID] = true
			r.Level = level
			step := "summary"
			if level == 3 {
				step = "topic"
			}
			result.Items = append(result.Items, Item{Pick: Pick{ID: r.ID, Level: level}, Ref: r.Ref, Path: c.path, Step: step})
		}
		result.Rows = append(result.Rows, r)
	}
	if s.options.Mode == "manual" && len(result.Items) != len(s.levels) {
		return Sample{}, ErrSelection
	}
	if len(result.Items) == 0 {
		return result, nil
	}
	slices.SortFunc(result.Items, func(a, b Item) int { return cmp.Compare(a.ID, b.ID) })
	data, err := json.Marshal([]any{result.Head, result.Items})
	if err != nil {
		return Sample{}, ErrSelection
	}
	result.Digest = hash("local-sample-v1\x00", data)
	return result, nil
}
