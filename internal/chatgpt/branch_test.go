package chatgpt

import (
	_ "embed"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/archive"
)

//go:embed testdata/branches.json
var branching string

func interpreted(t *testing.T, raw string) archive.Input {
	t.Helper()
	r, err := Inspect(t.Context(), strings.NewReader(raw), 1)
	if err != nil || len(r.Inputs) != 1 {
		t.Fatal("未按可见关系保留一条会话", err)
	}
	return r.Inputs[0].Input
}

func TestBranchEdges(t *testing.T) {
	in := interpreted(t, branching)
	if len(in.Messages) != 3 || in.Branch == nil || in.Branch.Tip != "m2" {
		t.Fatal("选择没有落到消息 ID")
	}
	ref, _ := archive.Identify(in)
	for _, raw := range []string{
		strings.Replace(branching, `"decline", "pick"`, `"pick","decline"`, 1),
		strings.ReplaceAll(branching, `"pick"`, `"zz"`),
		strings.ReplaceAll(branching, `"choices"`, `"yy"`),
	} {
		if other, _ := archive.Identify(interpreted(t, raw)); other != ref {
			t.Fatal("包装节点变化产生新版本")
		}
	}
	for _, tip := range []string{"pick", "decline", ""} {
		raw := strings.Replace(branching, `"current_node": "pick"`, `"current_node":"`+tip+`"`, 1)
		alt := interpreted(t, raw)
		path := alt.Selected()
		if tip == "" {
			if path != nil || alt.Branch.Tip != "" {
				t.Fatal("试图猜测当前分支")
			}
			continue
		}
		if len(path) != 2 || path[0].Text != "A 重试，B 先检查。" || (path[1].Text == "我选 B") != (tip == "pick") {
			t.Fatal("选择和上文不能同时定位")
		}
	}
}

// 早先将这些关系问题整条隔离。现在必须留下断点，同时继续拒绝自动选路径。
func TestDisconnectedEvidence(t *testing.T) {
	for _, tc := range []struct{ old, next, missing string }{
		{`"current_node": "b"`, `"current_node":"a"`, "current"},
		{`"current_node": "b"`, `"current_node":"missing"`, "current"},
		{`"children": ["b"]`, `"children": ["missing"]`, "child"},
		{`"children": ["b"]`, `"children": []`, "parent"},
		{`"parent": "a"`, `"parent":"gone"`, "parent"},
	} {
		in := interpreted(t, alter(t, tc.old, tc.next))
		if in.Branch == nil || len(in.Messages) != 2 || in.Selected() != nil {
			t.Fatal("丢失可见消息或擅自选择")
		}
		if tc.missing != "current" && in.Messages[1].Parent != "" {
			t.Fatal("拼接矛盾的父子关系")
		}
		found := false
		for _, g := range in.Branch.Gaps {
			found = found || g.Relation == tc.missing
		}
		if !found {
			t.Fatal("缺口没有定位到断点")
		}
	}
	solo := `{"id":"discussion","title":"抉择","current_node":"pick","mapping":{"pick":{"id":"pick","parent":"gone","children":[],"message":{"id":"m2","author":{"role":"user"},"content":{"content_type":"text","parts":["我选 B"]}}}}}`
	in := interpreted(t, solo)
	if len(in.Messages) != 1 || in.Messages[0].Text != "我选 B" || in.Selected() != nil || in.Branch.Gaps[0].Node != "gone" {
		t.Fatal("缺失上文时补造了选项")
	}
}

func TestCyclicOrDuplicateEdge(t *testing.T) {
	cycle := strings.Replace(branching, `"parent": null`, `"parent":"pick"`, 1)
	cycle = strings.Replace(cycle, `"children": []`, `"children":["choices"]`, 1)
	for _, raw := range []string{cycle, strings.Replace(branching, `"decline", "pick"`, `"pick","decline","pick"`, 1), strings.Replace(branching, `"parent": null,`, ``, 1)} {
		if _, why := decode([]byte(raw), "set-1", "测试"); why == complete {
			t.Fatal("循环、重复边或未注明起点的关系混入归档")
		}
	}
}

func TestIncompleteTreeKeepsDeclaredChoice(t *testing.T) {
	damaged := strings.Replace(branching, `"decline", "pick"`, `"decline", "pick","lost"`, 1)
	seen := map[archive.Ref]bool{}
	for _, choice := range []string{"pick", "decline", ""} {
		raw := strings.Replace(damaged, `"current_node": "pick"`, `"current_node":"`+choice+`"`, 1)
		in := interpreted(t, raw)
		ref, err := archive.Identify(in)
		if err != nil || in.Selected() != nil || in.Branch == nil || len(in.Branch.Gaps) != 1 || seen[ref] {
			t.Fatal("另一支缺项抹去了导出选择，或仍允许提炼")
		}
		seen[ref] = true
	}
}
