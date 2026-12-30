package archive

import (
	"reflect"
	"slices"
	"testing"
)

func extend(in Input, text string) Input {
	in.Messages = append(slices.Clone(in.Messages), Message{Key: "new", Position: len(in.Messages) + 1, Parent: in.Messages[len(in.Messages)-1].Key, Role: "user", Text: text})
	return in
}

func TestMessageVersionIndependentOfPosition(t *testing.T) {
	in := exampleInput()
	id := mustRef(t, in).ID
	m := in.Messages[1]
	base := messageVersion(id, m)
	m.Position, m.Parent = 17, "another-parent"
	if !hashID.MatchString(base) || messageVersion(id, m) != base || messageVersion(id+"1", m) == base {
		t.Fatal("消息身份没有与位置分开")
	}
	for _, change := range []func(*Message){
		func(m *Message) { m.Text += " " }, func(m *Message) { m.Role = "unknown" }, func(m *Message) { m.At = "2026-01-01T01:01:01Z" }, func(m *Message) { m.Key += "other" },
	} {
		v := m
		change(&v)
		if messageVersion(id, v) == base {
			t.Fatal("消息修改没有独立版本")
		}
	}
}

func TestCompareLaterViews(t *testing.T) {
	first := exampleInput()
	f := mustRef(t, first)
	more := extend(first, "新增答复")
	m := mustRef(t, more)
	a := compareVersions(m, more)
	a.consider(f, first, nil)
	d := a.plan
	if d.Basis != f.Version || d.Relation != "append" || len(d.Order) != 3 || d.Order[0].Change != "same" || d.Order[1].From != f.Version || d.Order[2].Change != "added" || d.Order[2].From != "" {
		t.Fatal("不能只追加新的消息")
	}
	for _, change := range []func(*Input){
		func(i *Input) { i.Title += "改名" }, func(i *Input) { i.Messages[1].Role = "unknown" }, func(i *Input) { i.Created = "2025-12-31T00:00:00Z" },
	} {
		v := extend(first, "新增答复")
		change(&v)
		b := compareVersions(mustRef(t, v), v)
		b.consider(f, first, nil)
		if b.plan.Relation != "parallel" {
			t.Fatal("元数据或原话变化也被当作尾部追加")
		}
	}
	edit := extend(first, "改过的答复")
	c := compareVersions(mustRef(t, edit), edit)
	c.consider(f, first, nil)
	c.consider(m, more, &d)
	e := c.plan
	if e.Relation != "parallel" || e.Basis != m.Version || e.Order[2].Change != "revised" || e.Order[2].From != "" || e.Order[1].From != f.Version {
		t.Fatal("较短的旧前缀掩盖了同键编辑，或引用未指向正文所在版本")
	}
	// 即使比照版本尚未补回文字、枚举顺序相反，也要选同一依据。
	more.Messages[0].Text, more.Messages[1].Text = "", ""
	reverse := compareVersions(mustRef(t, edit), edit)
	reverse.consider(m, more, &d)
	reverse.consider(f, first, nil)
	if !reflect.DeepEqual(e, reverse.plan) {
		t.Fatal("文件顺序影响版本判定")
	}
}

func TestChangedPathReusesOnlyContent(t *testing.T) {
	before := fork()
	r := mustRef(t, before)
	after := fork()
	after.Messages[3].Parent = "m1"
	c := compareVersions(mustRef(t, after), after)
	c.consider(r, before, nil)
	if c.plan.Relation != "parallel" || len(c.plan.Order) != 4 || c.plan.Order[3].Change != "moved" || c.plan.Order[3].From != r.Version {
		t.Fatal("切换上文改变了原话或被误判成追加")
	}
	after = fork()
	after.Branch.Tip = "a"
	c = compareVersions(mustRef(t, after), after)
	c.consider(r, before, nil)
	if c.plan.Relation != "parallel" || c.plan.Basis != r.Version {
		t.Fatal("忽略路径选择")
	}
	for _, entry := range c.plan.Order {
		if entry.Change != "same" || entry.From != r.Version {
			t.Fatal("切换分支重复保存未改变的消息")
		}
	}
}

func TestEqualCoveragePrefersCompletePrefix(t *testing.T) {
	first := exampleInput()
	ref := mustRef(t, first)
	added := extend(first, "继续")
	other := exampleInput()
	other.Title = "另一份标题"
	otherRef := mustRef(t, other)
	c := compareVersions(mustRef(t, added), added)
	c.consider(otherRef, other, nil)
	c.consider(ref, first, nil)
	if c.plan.Basis != ref.Version || c.plan.Relation != "append" {
		t.Fatal("并列候选覆盖了完整前缀")
	}
	c.consider(otherRef, other, nil)
	if c.plan.Basis != ref.Version || c.plan.Relation != "append" {
		t.Fatal("结果依赖枚举顺序")
	}
}
