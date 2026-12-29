package archive

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func fork() Input {
	in := exampleInput()
	in.Source, in.Collection = "chatgpt", "set-2"
	in.Branch = &Branch{Tip: "b"}
	in.Messages = append(in.Messages,
		Message{Key: "a", Position: 3, Parent: "m2", Role: "user", Text: "选 A"},
		Message{Key: "b", Position: 4, Parent: "m2", Role: "user", Text: "选 B"})
	return in
}

func TestBranchSelectionAndVersion(t *testing.T) {
	linear := exampleInput()
	if mustRef(t, linear).Version != "d100e2037cf574363c3a34deddb4c170065408975e5d61900cc67f4b68f583a7" || !slices.Equal(linear.Selected(), linear.Messages) {
		t.Fatal("完整单路径指纹或阅读顺序不兼容")
	}
	in := fork()
	r := mustRef(t, in)
	in.Branch.Gaps = []Gap{}
	if mustRef(t, in) != r {
		t.Fatal("零个缺口被拆成两个版本")
	}
	for _, arm := range []int{2, 3} {
		in.Branch.Tip = in.Messages[arm].Key
		f := mustRef(t, in)
		if f.ID != r.ID || (f.Version == r.Version) != (arm == 3) {
			t.Fatal("切换路径未生成独立版本")
		}
		path := in.Selected()
		if len(path) != 3 || path[0] != in.Messages[0] || path[1] != in.Messages[1] || path[2] != in.Messages[arm] {
			t.Fatal("拼接了互斥选择或遗失上文")
		}
	}
	in.Branch.Tip = ""
	if got := mustRef(t, in); got.Version == r.Version || in.Selected() != nil {
		t.Fatal("未判明的路径被默认选取")
	}
	body := string(markdown(in, mustRef(t, in)))
	for _, part := range []string{"分支未知", "选 A", "选 B", "上文为第 2 条"} {
		if !strings.Contains(body, part) {
			t.Errorf("阅读版未区分路径，缺 %s", part)
		}
	}
}

func TestIncompleteBranch(t *testing.T) {
	in := fork()
	in.Messages = []Message{{Key: "b", Position: 1, Role: "user", Text: "我选 B"}}
	in.Branch = &Branch{Gaps: []Gap{{Message: "b", Relation: "parent", Node: "missing"}}}
	r := mustRef(t, in)
	if in.Selected() != nil || !strings.Contains(string(markdown(in, r)), "缺口") {
		t.Fatal("缺少选项仍有可用路径")
	}
	for _, change := range []func(*Input){
		func(i *Input) { i.Branch.Tip = "b" }, func(i *Input) { i.Branch.Gaps[0].Message = "absent" }, func(i *Input) { i.Branch.Gaps[0].Relation = "other" }, func(i *Input) { i.Branch.Gaps[0].Node = "" }, func(i *Input) { i.Branch.Gaps = nil },
	} {
		c := in
		c.Branch = &Branch{Gaps: slices.Clone(in.Branch.Gaps)}
		change(&c)
		if _, err := Identify(c); err == nil {
			t.Error("未拒绝错误的缺口声明")
		}
	}
}

func TestCurrentGapIsExclusive(t *testing.T) {
	in := fork()
	lost := Gap{Relation: "current", Node: "lost"}
	in.Branch = &Branch{Gaps: []Gap{lost, {Relation: "child", Node: "missing"}}}
	mustRef(t, in)
	for _, b := range []*Branch{
		{Declared: "a", Gaps: []Gap{lost}},
		{Gaps: []Gap{lost, {Relation: "current", Node: "other"}}},
	} {
		in.Branch = b
		if _, err := Identify(in); err == nil {
			t.Error("接受互相矛盾的当前节点")
		}
	}
}

func TestInvalidTree(t *testing.T) {
	for _, change := range []func(*Input){
		func(i *Input) { i.Branch = nil }, func(i *Input) { i.Branch.Tip = "missing" }, func(i *Input) { i.Branch.Tip = "m2" },
		func(i *Input) { i.Messages[0].Parent = "b" }, func(i *Input) { i.Messages[2].Parent = "a" }, func(i *Input) { i.Messages[2].Parent = "other" },
		func(i *Input) { i.Source, i.Collection = "example", "sample" },
	} {
		in := fork()
		change(&in)
		if _, err := Identify(in); err == nil || in.Selected() != nil {
			t.Error("接受未知节点、回路或无依据的路径")
		}
	}
}

func TestRejectOversizeEdgesBeforeEncoding(t *testing.T) {
	// 一个正文键被许多节点引用。原导出里每条边很短，展开后可能远超单条证据上限。
	in := fork()
	key := strings.Repeat("k", 4096)
	in.Messages[1].Key = key
	in.Messages[2].Parent, in.Messages[3].Parent = key, key
	in.Branch.Tip = ""
	for i := range 520 {
		in.Branch.Gaps = append(in.Branch.Gaps, Gap{Relation: "child", Message: key, Node: strconv.Itoa(i)})
	}
	if in.validPath() {
		t.Fatal("直到整份 JSON 展开后才拦截过量关系")
	}
}

func TestMarkdownKeepsBranchPosition(t *testing.T) {
	in := fork()
	in.Messages[2].Key, in.Messages[3].Key = "a b", "a\tb"
	in.Branch.Tip = "a b"
	left := mustRef(t, in)
	a := string(markdown(in, left))
	in.Branch.Tip = "a\tb"
	right := mustRef(t, in)
	b := string(markdown(in, right))
	if a == b || !strings.Contains(a, "止于第 3 条") || !strings.Contains(b, "止于第 4 条") || !strings.Contains(a, left.Version) || !strings.Contains(b, right.Version) {
		t.Fatal("选中的位置被空白字符折叠或遗漏视图版本")
	}
}

func TestPreviousReadingReceiptSurvivesUpgrade(t *testing.T) {
	ctx := t.Context()
	a := openArchive(t, t.TempDir())
	in := fork()
	ref := mustRef(t, in)
	r := request(t, a, in, "1")
	// 按上一版已冻结的操作和阅读格式模拟升级前强停。必须继续原操作，不能换成新版字节。
	e := evidence{Schema: 1, Ref: ref, Input: in, Write: local.SourceWrite{Operation: ref.operation(), Root: r.Root, Record: ref.Scope(), Path: ref.path()}}
	if err := a.persist(e, 0); err != nil {
		t.Fatal(err)
	}
	old := readingCopy(in, ref, 1, nil)
	if !strings.Contains(string(old), "版本 1") || strings.Contains(string(old), ref.Version) || !strings.Contains(string(old), "导出选中路径止于消息 b") {
		t.Fatal("上一版夹具失真")
	}
	if err := a.stage(ctx, e, ref.store(r.Grant, in.Location), old); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Save(ctx, r); err != nil {
		t.Fatal("不能继续已有暂存", err)
	}
	if done, err := a.Confirmed(ctx, r); err != nil || !done {
		t.Fatal("不能核实原版回执", err)
	}
	permit(t, a, policy.Read, ref, "2")
	if _, err := a.Read(ctx, ref); err != nil {
		t.Fatal("旧版证据不能阅读", err)
	}
}

// 第二版已发布的首份仍按字符实体编码核对，新版增量使用第三版格式单独定位。
func TestDeltaFromSecondReadingFormat(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	a := openArchive(t, dir)
	first := chatInput()
	first.Messages[1].Key = "空格\t\n分隔"
	ref := mustRef(t, first)
	r := request(t, a, first, "1")
	e := evidence{Schema: 2, Ref: ref, Input: first, Write: ref.write(r.Root, false)}
	if err := a.persist(e, 0); err != nil {
		t.Fatal(err)
	}
	body := e.body()
	if !strings.Contains(string(body), "消息 空格  分隔") {
		t.Fatal("旧格式夹具无效")
	}
	if err := a.stage(ctx, e, ref.store(r.Grant, first.Location), body); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Save(ctx, r); err != nil {
		t.Fatal("旧首份无法继续", err)
	}
	next := extend(first, "原话的后续")
	addition, _ := saveVersion(t, a, next, "2")
	permit(t, a, policy.Read, addition, "3")
	got, err := a.Read(ctx, addition)
	if err != nil || !slices.Equal(got.Input.Messages, next.Messages) {
		t.Fatal("增量未复原旧版原话", err)
	}
}
