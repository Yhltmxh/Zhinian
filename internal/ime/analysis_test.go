package ime

import (
	"crypto/sha256"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// 摘要取自独立筛出的两版音节列表，每行一个，以 LF 结束，不从产品常量推导期望值。
func TestSyllableList(t *testing.T) {
	s := strings.Join(syllables, "\n") + "\n"
	if len(syllables) != 414 || fmt.Sprintf("%x", sha256.Sum256([]byte(s))) != "292015cc0218441b6d7d8d5f92f3d796ecc52c27e40a4dcd6685008beaa27035" {
		t.Fatal("音节、去重或排序与两版快照不一致")
	}
	for _, code := range syllables {
		if len(Preview(1, []Row{word(1, "字", code)}).Errors) > 0 {
			t.Fatalf("未接受音节 %s", code)
		}
	}
}

func TestSyllableSpelling(t *testing.T) {
	for _, tc := range []struct{ text, code string }{{"女略去", "nv lve qu"}, {"攻略", "gong lve"}, {"知年", "zhi nian"}, {"虐", "nve"}, {"〇", "ling"}} {
		if p := Preview(1, []Row{word(1, tc.text, tc.code)}); len(p.Errors) != 0 {
			t.Errorf("拒绝表内拼写 %s", tc.code)
		}
	}
	for _, code := range []string{"lue", "nue", "n", "hm", "nvv", "zhii", strings.Repeat("a", 60000)} {
		r := word(1, "略", code)
		r.Selected = false
		if p := Preview(1, []Row{r}); len(p.Errors) != 1 || p.Errors[0].Reason != "spelling" || p.Errors[0].Field != "code" || p.Dictionary != "" {
			t.Error("未拦下表外音节")
		}
	}
}

func TestDuplicateChoice(t *testing.T) {
	for _, r := range []Row{word(1, "知年", "zhi nian"), phrase(1, "已收到", "ysd")} {
		dup := r
		dup.ID = word(2, "", "").ID
		p := Preview(2, []Row{r, dup})
		if len(p.Errors) != 1 || p.Errors[0] != (Issue{Line: 2, Related: 1, Field: "row", Reason: "duplicate"}) || p.Dictionary != "" || p.Table != "" || len(p.Notices) != 0 {
			t.Fatal("重复勾选必须先处理", p.Errors)
		}
		r.Selected = false
		if p := Preview(2, []Row{r, dup}); len(p.Errors) != 0 || len(p.Notices) != 0 || p.Words+p.Phrases != 1 {
			t.Fatal("取消勾选后仍然重复")
		}
	}
}

func TestReadingsAndCodes(t *testing.T) {
	rows := []Row{phrase(1, "备选", "chong"), word(2, "重", "zhong"), word(3, "中", "zhong"), word(4, "重", "chong"), word(5, "知年", "zhi nian"), phrase(6, "约定", "zhinian"), phrase(7, "第二句", "zhinian")}
	want := []Notice{
		{Line: 3, Related: 2, Reason: "homophone"},
		{Line: 4, Related: 2, Reason: "reading"},
		{Line: 4, Related: 1, Reason: "cross"},
		{Line: 6, Related: 5, Reason: "cross"},
		{Line: 7, Related: 6, Reason: "shortcut"},
		{Line: 7, Related: 5, Reason: "cross"},
	}
	for range 3 {
		if p := Preview(1, rows); len(p.Errors) > 0 || p.Words != 4 || p.Phrases != 3 || !reflect.DeepEqual(p.Notices, want) {
			t.Fatal("未按行稳定提示同音、多音和跨表冲突", p.Notices)
		}
	}
	rows[3].Selected = false
	rows[4].Selected = false
	if p := Preview(1, rows); !reflect.DeepEqual(p.Notices, []Notice{want[0], want[4]}) {
		t.Fatal("排除项仍参与重码")
	}
}

func TestCollapsedSpelling(t *testing.T) {
	// 单个音节与两个音节连写结果相同，但不能作为同音词处理。
	rows := []Row{word(1, "先", "xian"), word(2, "西安", "xi an"), phrase(3, "地点", "xian")}
	for _, order := range [][]Row{rows, {rows[2], rows[0], rows[1]}, {rows[0], rows[2], rows[1]}} {
		p := Preview(1, order)
		found := make(map[int]bool)
		for _, n := range p.Notices {
			if n.Reason != "cross" || n.Line <= n.Related || order[n.Line-1].Kind == order[n.Related-1].Kind {
				t.Fatal("冲突行与分词错误", n)
			}
			found[n.Line], found[n.Related] = true, true
		}
		if len(p.Errors) > 0 || len(p.Notices) != 2 || len(found) != 3 {
			t.Fatal("至少一行未提示", p.Notices)
		}
	}
	rows[1].Selected = false
	if p := Preview(1, rows); len(p.Notices) != 1 || p.Notices[0].Related != 1 {
		t.Fatal("排除仍然报错")
	}
}

func TestManySharedKeys(t *testing.T) {
	var rows []Row
	for i := range MaxRows / 2 {
		rows = append(rows, word(i+1, string(rune('中'+i)), "zhong"))
	}
	for i := len(rows); i < MaxRows; i++ {
		rows = append(rows, phrase(i+1, fmt.Sprint(i), "zhong"))
	}
	p := Preview(1, rows)
	if len(p.Errors) > 0 || len(p.Notices) != 2*MaxRows-3 {
		t.Fatal("同码应覆盖每行且不两两展开", len(p.Notices))
	}
}

func TestEmptyHeaders(t *testing.T) {
	rows := []Row{phrase(1, "测试", "cs"), word(2, "知年", "zhi nian")}
	for _, sel := range [][2]bool{{true, false}, {false, true}, {false, false}} {
		rows[0].Selected, rows[1].Selected = sel[0], sel[1]
		p := Preview(3, rows)
		if len(p.Errors) != 0 || p.Phrases+p.Words > 1 || (p.Table == testHeader) == sel[0] || strings.HasSuffix(p.Dictionary, "...\n") == sel[1] || !strings.Contains(p.Dictionary, "version: \"3\"\n") {
			t.Fatal("空表须保留文件头")
		}
	}
	if p := Preview(0, nil); len(p.Errors) == 0 || p.Dictionary != "" || p.Table != "" {
		t.Fatal("版本 0 可输出")
	}
}
