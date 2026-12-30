package distill

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/archive"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func example(t *testing.T, i int) archive.Grouped {
	t.Helper()
	in := archive.Input{Source: "chatgpt", Collection: "set-1", Title: "普通", Location: "1", Key: fmt.Sprint(i), Created: time.Date(2026, 1, 1+i, 0, 0, 0, 0, time.UTC).Format(time.RFC3339),
		Messages: []archive.Message{{Position: 1, Role: "user", Key: "m", Text: "不出现在清单中的合成原话"}}}
	return grouped(t, in)
}

func grouped(t *testing.T, in archive.Input) archive.Grouped {
	t.Helper()
	ref, err := archive.Identify(in)
	if err != nil {
		t.Fatal(err)
	}
	return archive.Grouped{Ref: ref, Input: in, Group: policy.Group{Source: ref.Source, Collection: ref.Collection, Conversation: ref.ID}}
}

func run(t *testing.T, st policy.Status, o Options, all ...archive.Grouped) (Sample, error) {
	t.Helper()
	s, err := NewSampler(st, o)
	if err != nil {
		return Sample{}, err
	}
	for _, g := range all {
		if err := s.Add(g.Ref.Scope(), g); err != nil {
			return Sample{}, err
		}
	}
	return s.Finish()
}

func willing() policy.Status {
	return policy.Status{Head: policy.Head{Identity: strings.Repeat("1", 64), Revision: 1}}
}

func TestHundredSwapOneAndFreezeExactSteps(t *testing.T) {
	var all []archive.Grouped
	for i := range 100 {
		all = append(all, example(t, i))
	}
	st := willing()
	o := Options{Mode: "recommend", Count: 5}
	a, err := run(t, st, o, all...)
	if err != nil || len(a.Items) != 5 || len(a.Rows) != 100 || len(a.Digest) != 64 || a.Rows[0].Ref != all[99].Ref {
		t.Fatal("未优先新近会话", err)
	}
	if body, err := json.Marshal(a); err != nil || strings.Contains(string(body), "合成原话") {
		t.Fatal("清单留存原话")
	}
	o.Mode = "manual"
	for _, item := range a.Items {
		if item.Step != "summary" || item.Level != 2 || len(item.Path) != 64 {
			t.Fatal("未固定摘要步骤与已选路径")
		}
		o.Selected = append(o.Selected, item.Pick)
	}
	removed := o.Selected[0]
	o.Selected[0] = Pick{ID: all[1].Ref.Scope(), Level: 3}
	b, err := run(t, st, o, all...)
	if err != nil || len(b.Items) != 5 || b.Digest == a.Digest {
		t.Fatal("换一条后摘要未变", err)
	}
	changed := false
	for _, item := range b.Items {
		if item.ID == removed.ID {
			t.Fatal("换出项仍在")
		}
		if item.ID == o.Selected[0].ID {
			changed = item.Step == "topic" && item.Level == 3
		}
	}
	if !changed {
		t.Fatal("未换入主题步骤")
	}
	slices.Reverse(o.Selected)
	slices.Reverse(all)
	all = append(all, example(t, 200))
	c, err := run(t, st, o, all...)
	if err != nil || b.Digest != c.Digest || !slices.Equal(c.Items, b.Items) {
		t.Fatal("未选项、顺序或新导入改变本批", err)
	}
	o.Selected[4].Level = 2
	d, err := run(t, st, o, all...)
	if err != nil || d.Digest == c.Digest {
		t.Fatal("调整层级未重算")
	}
	st.Head.Revision++
	if e, err := run(t, st, o, all...); err != nil || e.Digest == d.Digest {
		t.Fatal("沿用旧批准范围")
	}
	o.Selected = nil
	if e, err := run(t, st, o, all...); err != nil || e.Digest != "" || len(e.Items) != 0 {
		t.Fatal("清空后自动回填")
	}
}

func TestRestrictedAndUncertainStayOutBeforeRanking(t *testing.T) {
	st := willing()
	x, y, z := example(t, 1), example(t, 2), example(t, 3)
	x.Category.Domain = "高优先级"
	x.Group.Domain = strings.Repeat("a", 64)
	z.Group.Domain = strings.Repeat("b", 64)
	z.Category.Domain = "普通"
	limit, _ := x.Group.RuleFor("domain")
	st.Restrictions = []policy.Restriction{{ID: "G", Rule: limit}}
	o := Options{Mode: "recommend", Count: 5, Priority: x.Category.Domain, Keyword: "合成"}
	a, err := run(t, st, o, x, y, z)
	if err != nil || len(a.Items) != 1 || a.Items[0].Ref != z.Ref || !a.Rows[0].Hit {
		t.Fatal("排除范围有误", err)
	}
	for _, r := range a.Rows[1:] {
		if r.Hit || r.Characters != 0 || r.Level != 1 || r.State != "only" && r.State != "unknown" {
			t.Fatal("先排序再拒绝")
		}
	}
	for _, g := range []archive.Grouped{x, y} {
		o.Mode = "manual"
		o.Selected = []Pick{{ID: g.Ref.Scope(), Level: 3}}
		if _, err := run(t, st, o, x, y, z); !errors.Is(err, ErrSelection) {
			t.Fatal("手选绕过拒绝")
		}
	}
	o.Mode = "recommend"
	o.Selected = nil
	st.Restrictions = nil
	o.Excluded = []string{x.Ref.ID}
	if b, err := run(t, st, o, x, y, z); err != nil || len(b.Items) != 2 || b.Rows[2].State != "excluded" || b.Rows[2].Hit {
		t.Fatal("排除项参加推荐")
	}
	o.Excluded = nil
	if b, err := run(t, st, o, x, y, z); err != nil || b.Rows[0].Ref != x.Ref {
		t.Fatal("优先领域未生效")
	}
}

func TestBranchAndOneVersionPerConversation(t *testing.T) {
	st := willing()
	orig := example(t, 1).Input
	orig.Messages = append(orig.Messages, archive.Message{Key: "a", Parent: "m", Role: "assistant", Text: "旁支", Position: 2}, archive.Message{Key: "b", Parent: "m", Role: "assistant", Text: "主线", Position: 3})
	orig.Branch = &archive.Branch{}
	unknown := grouped(t, orig)
	orig.Branch = &archive.Branch{Tip: "b"}
	x := grouped(t, orig)
	orig.Branch = &archive.Branch{Tip: "a"}
	y := grouped(t, orig)
	o := Options{Mode: "recommend", Count: 5, Keyword: "旁支"}
	a, err := run(t, st, o, x, unknown, y)
	if err != nil || len(a.Items) != 1 || a.Items[0].Ref != y.Ref || a.Rows[1].Hit || a.Rows[2].State != "branch" {
		t.Fatal("混入旁支、缺口或重复版本", err)
	}
	o.Mode = "manual"
	for _, picks := range [][]Pick{
		{{ID: unknown.Ref.Scope(), Level: 2}}, {{ID: x.Ref.Scope(), Level: 1}}, {{ID: y.Ref.Scope(), Level: 4}},
		{{ID: x.Ref.Scope(), Level: 2}, {ID: y.Ref.Scope(), Level: 3}}, {{ID: "missing", Level: 2}},
	} {
		o.Selected = picks
		if _, err := run(t, st, o, x, y, unknown); !errors.Is(err, ErrSelection) {
			t.Fatal("接受不完整或重复选择")
		}
	}
}

func TestExactProjectDatesAndFallbackWithoutTime(t *testing.T) {
	x := example(t, 0)
	x.Group.Project = strings.Repeat("a", 64)
	x.Group.Manual = strings.Repeat("b", 64)
	x.Category.Project = "同名"
	y := example(t, 1)
	y.Group.Project = x.Group.Project
	z := y.Input
	z.Created = ""
	z.Key = "无时间"
	n := grouped(t, z)
	st := willing()
	o := Options{Mode: "recommend", Count: 10, After: "2026-01-01", Before: "2026-01-01", Project: x.Group.Manual}
	a, err := run(t, st, o, x, y, n)
	if err != nil || len(a.Items) != 1 || a.Items[0].Ref != x.Ref || a.Rows[0].Project != x.Group.Manual || a.Rows[0].SourceID != x.Group.Project {
		t.Fatal("手动项目或日期边界失效", err)
	}
	o.Project = x.Group.Project
	if b, err := run(t, st, o, x, y, n); err != nil || len(b.Items) != 0 {
		t.Fatal("仍按原项目圈选")
	}
	o.Project = ""
	o.Before = "2026-01-02"
	if b, err := run(t, st, o, x, y, n); err != nil || len(b.Items) != 2 {
		t.Fatal("未知时间进入日期范围")
	}
	o.Conversation = y.Ref.ID
	if b, err := run(t, st, o, x, y, n); err != nil || len(b.Items) != 1 || b.Items[0].Ref != y.Ref {
		t.Fatal("圈选会话错误")
	}
	for _, bad := range []Options{
		{}, {Mode: "manual", Count: 1001}, {Mode: "recommend", Count: 2, After: "2026-02-31"},
		{Mode: "recommend", Count: 2, Before: "2025-01-01", After: "2026-02-01"}, {Mode: "recommend", Count: 2, Project: "同名"},
		{Mode: "recommend", Count: 1, Selected: []Pick{{ID: y.Ref.Scope(), Level: 2}}}, {Mode: "recommend", Count: 2, Keyword: "\x00"},
	} {
		if _, err := NewSampler(st, bad); !errors.Is(err, ErrSelection) {
			t.Fatal("错误范围未拒绝")
		}
	}
}

func TestRankTitleLengthAndKeywordWithStableTies(t *testing.T) {
	var all []archive.Grouped
	for i, title := range []string{"短对话", "长对话", "系统排查", "专题 Go", "没有命中"} {
		in := example(t, i).Input
		in.Created = ""
		in.Title = title
		if i == 1 {
			in.Messages[0].Text = strings.Repeat("长", 900)
		}
		if i == 4 {
			in.Messages[0].Text = "golang"
		}
		all = append(all, grouped(t, in))
	}
	o := Options{Mode: "recommend", Count: 1, Keyword: "go"}
	a, err := run(t, willing(), o, all...)
	if err != nil {
		t.Fatal(err)
	}
	for i, j := range []int{3, 4, 2, 1, 0} {
		if a.Rows[i].Ref != all[j].Ref {
			t.Fatal("关键词、标题或长度优先级冲突", i)
		}
	}
	slices.Reverse(all)
	b, err := run(t, willing(), o, all...)
	if err != nil || a.Digest != b.Digest || !slices.Equal(a.Rows, b.Rows) {
		t.Fatal("同一输入排序不稳定")
	}
}
