package archive

import (
	"slices"
	"strconv"
	"strings"
	"testing"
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
