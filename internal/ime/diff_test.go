package ime

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestDiffSelection(t *testing.T) {
	row := func(n, text, code string, selected bool) Row {
		return Row{ID: strings.Repeat(n, 32), Kind: "phrase", Text: text, Code: code, Selected: selected}
	}
	before := []Row{
		row("1", "保留", "aa", true),
		row("2", "旧文本", "bb", true),
		row("3", "排除", "cc", true),
		row("4", "新选择", "dd", false),
		row("5", "未选", "ee", false),
		row("6", "同文新行", "ff", true),
		row("7", "改码", "gg", true),
	}
	after := []Row{
		row("7", "改码", "hh", true),
		row("8", "同文新行", "ff", true),
		row("5", "仍不显示", "zz", false),
		before[0],
		row("3", "排除后修改", "cc", false),
		row("2", "改后", "bb", true),
		row("4", "新选择", "dd", true),
	}
	a, b := slices.Clone(before), slices.Clone(after)
	want := Difference{
		Added: []Row{b[1], b[6]}, Removed: []Row{a[2], a[5]},
		Changed: []Change{{Before: a[6], After: b[0]}, {Before: a[1], After: b[5]}}, Unchanged: []Row{a[0]},
	}
	got := Diff(before, after)
	if !reflect.DeepEqual(want, got) || !reflect.DeepEqual(got, Diff(before, after)) {
		t.Fatal("未按选用项和稳定编号对照，或行序不稳定")
	}
	got.Unchanged[0].Text = "改动差异副本"
	if !slices.Equal(a, before) || !slices.Equal(b, after) {
		t.Fatal("比较改动了输入")
	}
	if d := Diff(after, nil); !slices.Equal(d.Removed, []Row{b[0], b[1], b[3], b[5], b[6]}) || len(d.Added)+len(d.Changed)+len(d.Unchanged) != 0 {
		t.Fatal("已核实基准后清空未逐行撤下")
	}
	if d := Diff(nil, nil); len(d.Added)+len(d.Changed)+len(d.Removed)+len(d.Unchanged) != 0 {
		t.Fatal("空表产生虚假差异")
	}
}
