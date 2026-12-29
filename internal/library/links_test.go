package library

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/archive"
	"github.com/Yhltmxh/Zhinian/internal/local"
)

func linkedNote(t *testing.T, v View, name string) string {
	t.Helper()
	for _, n := range v.Notes {
		if n.Path == name {
			return n.ID
		}
	}
	t.Fatal("没有找到对应的测试项")
	return ""
}

func TestResolveOnlyCurrentLibraryLinks(t *testing.T) {
	root := t.TempDir()
	raw := "\ufeff---\naliases: ['[[忽略]]']\n---\n# 网络\n[[关闭]] 和 [[握手]] [摘要](../笔记/TCP%20连接.md)\n" +
		"![拓扑](../图/网络%20图.png) [[重名]] [[缺失]] [不存在](找不到.md) [[K]]\n" +
		"<!--[注释](隐藏.md)--> %% [[注释]] %% `[[代码]]`\n    [[缩进]]\n~~~\n[[围栏]]\n~~~\n" +
		"[外部](https://example.invalid/) [系统](C:/a.md) [越界](../../private/x.md) [编码](%2e%2e/秘密.md) [隐藏](../.obsidian/x)\n" +
		"[[混<!-- 隔 -->合]] [拼接](混`合`写.md) \\[[字面]] [[子目录/关闭#小节]]"
	index := putNote(t, root, "索引/网络.md", raw)
	const target = "笔记/TCP 连接.md"
	putNote(t, root, target, "---\naliases: [关闭, 握手]\n---\n# 连接管理")
	putNote(t, root, "图/网络 图.png", "仅合成的附件")
	for _, f := range []string{"一/重名.md", "二/重名.md", "一/K.md", "二/K.md", "混 合.md", "秘密.md"} {
		putNote(t, root, f, "# 不该在此直接打开")
	}
	l, rootID := openNotes(t, t.TempDir(), root)
	grant := allowNotes(t, l, rootID, "1")
	list, err := l.Scan(t.Context(), grant, "", nil)
	if err != nil || list.Page != nil {
		t.Fatal("非选中页不应返回链接", err)
	}
	view, err := l.Scan(t.Context(), grant, linkedNote(t, list, "索引/网络.md"), nil)
	if err != nil || view.Page == nil || view.Page.LinksLimited {
		t.Fatal("取得索引失败", err)
	}
	id := linkedNote(t, list, target)
	want := []Link{
		{Text: "[[关闭]]", State: "note", ID: id},
		{Text: "[[握手]]", State: "note", ID: id},
		{Text: "[摘要](../笔记/TCP%20连接.md)", State: "note", ID: id},
		{Text: "![拓扑](../图/网络%20图.png)", State: "attachment", Path: "图/网络 图.png"},
		{Text: "[[重名]]", State: "ambiguous"}, {Text: "[[缺失]]", State: "missing"},
		{Text: "[不存在](找不到.md)", State: "missing"}, {Text: "[[K]]", State: "ambiguous"},
	}
	if !slices.Equal(view.Page.Links, want) {
		t.Errorf("同库定位、歧义或排除范围不符，得到 %d 项", len(view.Page.Links))
	}
	if data, err := os.ReadFile(index); err != nil || raw != string(data) || view.Page.Text != raw {
		t.Fatal("链接检查改写了源文件")
	}
}

func TestMoveAndReoccupyLink(t *testing.T) {
	root := t.TempDir()
	putNote(t, root, "索引.md", "[[原名]] [位置](原名.md)")
	file := putNote(t, root, "原名.md", "# 文件")
	l, id := openNotes(t, t.TempDir(), root)
	grant := allowNotes(t, l, id, "1")
	list, err := l.Scan(t.Context(), grant, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	index := linkedNote(t, list, "索引.md")
	old := linkedNote(t, list, "原名.md")
	if err := os.Rename(file, filepath.Join(root, "新名.md")); err != nil {
		t.Fatal(err)
	}
	page, err := l.Scan(t.Context(), grant, index, nil)
	if err != nil || len(page.Page.Links) != 2 {
		t.Fatal("移动后链接丢失", err)
	}
	for _, link := range page.Page.Links {
		if !link.Moved || link.State != "note" || link.ID != linkedNote(t, page, "新名.md") || link.ID == old {
			t.Fatal("未按核实的移动定位")
		}
	}
	putNote(t, root, "原名.md", "同名的新文件")
	page, err = l.Scan(t.Context(), grant, index, nil)
	if err != nil || len(page.Page.Links) != 2 {
		t.Fatal(err)
	}
	for _, link := range page.Page.Links {
		if link.State != "ambiguous" || link.ID != "" || link.Moved {
			t.Fatal("原位置有新文件仍自动跳转")
		}
	}
}

func TestSourceLinksLimitAndIssues(t *testing.T) {
	files := []local.MarkdownFile{{Path: "文件.md", Text: strings.Repeat("[[重号]] ", 129)}, {Path: "重号.md", Text: "同库阅读版"}}
	r := archive.Readings{Set: local.MarkdownSet{Files: files}, Marks: []archive.ReadingMark{{}, {Protection: "unknown", Issue: "duplicate"}}}
	list, _, err := SourceView(t.Context(), r, "当前许可", "", nil)
	if err != nil || list.Page != nil {
		t.Fatal(err)
	}
	v, _, err := SourceView(t.Context(), r, "当前许可", list.Notes[0].ID, nil)
	if err != nil || !v.Page.LinksLimited || len(v.Page.Links) != 128 {
		t.Fatal("未限制单页导航数", err)
	}
	for _, link := range v.Page.Links {
		if link.State != "ambiguous" || link.ID != "" {
			t.Fatal("关联未核实的重号文件")
		}
	}
}

func TestUnreadTwinAndPathBoundaries(t *testing.T) {
	root := t.TempDir()
	putNote(t, root, "索引.md", "[[同名]] [明确位置](甲/同名.md) [损坏的文件](乙/同名.md)")
	putNote(t, root, "甲/同名.md", "有标题")
	putNote(t, root, "乙/同名.md", "\xff")
	l, id := openNotes(t, t.TempDir(), root)
	grant := allowNotes(t, l, id, "1")
	list, err := l.Scan(t.Context(), grant, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	v, err := l.Scan(t.Context(), grant, linkedNote(t, list, "索引.md"), nil)
	if err != nil || v.Page == nil || len(v.Page.Links) != 3 || v.Page.Links[0].State != "ambiguous" ||
		v.Page.Links[1].State != "note" || v.Page.Links[2].State != "missing" {
		t.Error("不可读的同名项不应泄露或让另一项成为唯一候选")
	}
	for _, bad := range []string{"", ".", "x/../文件.md", "x//文件.md", "../../文件.md", "https://example.invalid", "file:目录", "%2fvar", "%5c", "%2e", "%2e%2e/x.md", "/x", "x.md#小节", "x.md?y", "%00", "%zz", "COM1", "保留.", ".obsidian/文件.md"} {
		if got := relativeTarget("领域/索引.md", bad); got != "" {
			t.Errorf("意外允许链接 %q", bad)
		}
	}
}

func TestUnverifiedPositionCannotResolveHistory(t *testing.T) {
	for _, kind := range []string{"folder", "hardlink", "blocked-parent"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			putNote(t, root, "索引.md", "[[旧名]] [读](原位置/旧名.md)")
			old := putNote(t, root, "原位置/旧名.md", "原件")
			l, id := openNotes(t, t.TempDir(), root)
			grant := allowNotes(t, l, id, "1")
			list, err := l.Scan(t.Context(), grant, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			index := linkedNote(t, list, "索引.md")
			if err := os.Rename(old, filepath.Join(root, "新名.md")); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "folder":
				if err := os.Mkdir(old, 0700); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				if err := os.Link(putNote(t, root, "另一份.md", "不同原件"), old); err != nil {
					t.Fatal(err)
				}
			case "blocked-parent":
				putNote(t, root, "原位置/.zhinian.lock", "合成运行目录标志")
			}
			v, err := l.Scan(t.Context(), grant, index, nil)
			if err != nil || v.Page == nil || len(v.Page.Links) != 2 {
				t.Fatal("未保留原链接", err)
			}
			for _, link := range v.Page.Links {
				if link.State != "ambiguous" || link.ID != "" {
					t.Fatal("被占用或未能检查的原位置仍可跳转")
				}
			}
		})
	}
}

func TestLinksIgnoreNonProse(t *testing.T) {
	for _, text := range []string{
		"> ~~~\n> [[示例]]\n> ~~~", "~~~\n~~~ ~\n[[示例]]\n~~~", "[[示例]](https://example.invalid/)",
		"### 行内 `第一行\n[[示例]]\n末行`", "文字 `演示 ```[[示例]]`", "<span title=\"[[示例]]\">文字</span>",
		"<!-- [[示例]] -->", "%% [[示例]] %%", "[示例](https://example.invalid/[[示例]])", "![示例](../.obsidian/[[示例]].md)",
	} {
		p := Page{Text: text + "\n\n[[正文]]"}
		if _, err := p.findLinks(t.Context(), "目录.md", make(linkIndex)); err != nil || len(p.Links) != 1 || p.Links[0].Text != "[[正文]]" {
			t.Errorf("错误识别 %q", text)
		}
	}
	m := metadata("未命名.md", "~~~\n~~~ ~\n# 错误\n#错误\n~~~\n# 正确\n#正确")
	if m.Title != "正确" || !slices.Equal(m.Tags, []string{"正确"}) {
		t.Fatal("代码中产生了标题或标签")
	}
}

func TestComparisonIsNotMarkup(t *testing.T) {
	for _, s := range []string{
		"当 t<5 时参考 [[等待]]",
		"若 x<y，打开 [图](图.png)",
		"TCP 重传计数 <10，详见 [[网络]]，持续 >20 秒",
		"比较 x<y && [[结论]] > z",
		"<span title=\"x>y [[应跳过]]\">正文 [[有效]]</span>",
		"<https://example.invalid/[[跳过]]> [[正常]]",
	} {
		p := Page{Text: s}
		if _, err := p.findLinks(t.Context(), "索引.md", make(linkIndex)); err != nil || len(p.Links) != 1 || strings.Contains(p.Links[0].Text, "跳过") {
			t.Errorf("标签与比较式混淆 %q", s)
		}
	}
}

func TestInvisibleAttachmentStaysUnresolved(t *testing.T) {
	files := []local.MarkdownFile{{Path: "索引.md", Text: "![图](%C2%A0) [附件](文件夹/%EF%BB%BF)"}}
	r := archive.Readings{Set: local.MarkdownSet{Files: files, Attachments: []string{"\u00a0", "文件夹/\ufeff"}}, Marks: []archive.ReadingMark{{}}}
	list, _, err := SourceView(t.Context(), r, "当前许可", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := SourceView(t.Context(), r, "当前许可", list.Notes[0].ID, nil)
	if err != nil || len(got.Page.Links) != 2 {
		t.Fatal(err)
	}
	for _, link := range got.Page.Links {
		if link.Path != "" || link.State != "missing" {
			t.Fatal("不可辨认的附件位置交给了页面")
		}
	}
}

func TestSourceLinkRechecksPublication(t *testing.T) {
	files := []local.MarkdownFile{{Path: "入口.md", Text: "[[对话]]"}, {Path: "对话.md", Text: "只读原件"}}
	r := archive.Readings{Set: local.MarkdownSet{Files: files}, Marks: []archive.ReadingMark{{}, {Scope: "归档版本"}}}
	list, _, err := SourceView(t.Context(), r, "当前许可", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	via := &LinkOrigin{From: list.Notes[0].ID, Number: 1}
	selected := list.Notes[1].ID
	v, scope, err := SourceView(t.Context(), r, "当前许可", selected, via)
	if err != nil || scope != "归档版本" || v.Page.Text != "只读原件" || len(v.Page.Links) != 0 {
		t.Fatal("没有按当前发布选择阅读版", err)
	}
	r.Set.Unavailable = []string{"失联/对话.md"}
	v, scope, err = SourceView(t.Context(), r, "当前许可", selected, via)
	if err != ErrChanged || scope != "" || v.Page != nil {
		t.Fatal("失联的同名原件仍允许链接跳转")
	}
}
