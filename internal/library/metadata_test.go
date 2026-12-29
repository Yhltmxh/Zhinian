package library

import (
	"slices"
	"strings"
	"testing"
)

func TestSimpleMetadata(t *testing.T) {
	raw := "\ufeff---\r\nzn_id: N4\r\ntags: [计算机网络, TCP, '协议/传输']  # 备注\r\naliases:\r\n  - TCP 关闭\r\n  - '关闭过程'\r\nother-key: >\r\n  未识别的语法\r\n---\r\n# TCP 连接管理\r\n\n## 关闭\n#TCP #TIME_WAIT 和 #资料/实验\n"
	m := metadata("计算机网络/TCP.md", raw)
	if m.ID != "N4" || m.Uncertain || m.Title != "TCP 连接管理" || m.Domain != "计算机网络" ||
		!slices.Equal(m.Tags, []string{"计算机网络", "TCP", "协议/传输", "TIME_WAIT", "资料/实验"}) || !slices.Equal(m.Aliases, []string{"TCP 关闭", "关闭过程"}) {
		t.Fatalf("简单属性或标签解析错误 %+v", m)
	}
	named := metadata("上层/下层/note.MD", "---\ntitle: \"主题：连接\"\ndomain: 技术\ntags:\n - 网络\n - TCP\n---\n# 另一个标题")
	if named.Title != "主题：连接" || named.Domain != "技术" || !slices.Equal(named.Tags, []string{"网络", "TCP"}) {
		t.Fatalf("没有使用明确指定的属性 %+v", named)
	}
	plain := metadata("手写.md", "不强行补属性")
	if plain.Title != "手写" || plain.ID != "" || plain.Domain != "" || plain.Uncertain {
		t.Fatal("人工无属性文件不应被误认", plain)
	}
}

func TestMetadataDoesNotGuess(t *testing.T) {
	for _, text := range []string{
		"---\nzn_id: N4\n'zn_id': N5\n---\n", "---\nzn_id: N4\n  extra\n---\n",
		"---\nzn_id: N4\n", "---\nzn_id: N4\nzn_id: N4\n---\n",
		"---\nzn_id: [N4]\n---\n", "---\nzn_id: \"N4\" extra\n---\n",
		"---\nzn_id: ../N4\n---\n", "---\nzn_id: *alias\n---\n",
		"---\nzn_id: N4\ntags: [x,\n---\n", "---\nzn_id: N4\n" + strings.Repeat("x", 65536) + "\n---\n",
	} {
		got := metadata("人工.md", text)
		if !got.Uncertain || got.ID != "" {
			t.Fatal("从未完整读懂的属性区认领了编号")
		}
	}
}

func TestMetadataIgnoresCodeAndComments(t *testing.T) {
	text := "~~~text\n# 错误\n#错误\n~~~~\n\n    # 代码\n<!--\n# 注释\n#注释\n-->\n# 正文标题\n\n内联 " + "`#忽略` #记录 #记录 #123\n" + "```\n#代码\n```\n" + "---\nzn_id: N8\n---"
	m := metadata("test.md", text)
	if m.Title != "正文标题" || m.ID != "" || !slices.Equal(m.Tags, []string{"记录"}) {
		t.Fatal("误读代码、注释或正文中的属性", m)
	}
}

func TestNoScalarCoercion(t *testing.T) {
	for _, line := range []string{"zn_id:N4", "zn_id: ' N4 '", "zn_id: null", "zn_id: True", "zn_id: FALSE", "zn_id: N4\nzn_id:N5", "zn_id: N4\ninvalid:value", "zn_id: N4\nother: [", "zn_id: N4\nother: \"没有结束", "other: {a: b\nzn_id: N4"} {
		if m := metadata("手写.md", "---\n"+line+"\n---\n"); !m.Uncertain || m.ID != "" {
			t.Errorf("无法确定的编号被当成稳定依据 %s", line)
		}
	}
	quoted := metadata("文件.md", "---\nzn_id: 'true'\ntitle: ' 有空格 '\n---\n")
	if quoted.Uncertain || quoted.ID != "true" || quoted.Title != " 有空格 " {
		t.Error("改写了引号内的内容")
	}
}

func TestPercentComments(t *testing.T) {
	raw := "%% 备注\n# 隐藏标题\n#隐去\n%%\n# 标题\n%% #示例 %% #记录\n`%%` #公开\n<!-- %% --> #末尾"
	got := metadata("笔记.md", raw)
	if got.Title != "标题" || !slices.Equal(got.Tags, []string{"记录", "公开", "末尾"}) {
		t.Fatal("注释产生了导航项")
	}
}

func TestWhitespaceOnlyMetadata(t *testing.T) {
	for _, p := range []string{" .md", "\u00a0.MD", "\u00a0/x.md", "\ufeff.md"} {
		m := metadata(p, "正文")
		if strings.TrimSpace(m.Title) == "" || m.Title == "\ufeff" || m.Domain != "" {
			t.Errorf("路径产生空标题或领域 %q", p)
		}
	}
	m := metadata("手写.md", "---\ntags: ['#  ']\n---\n笔记")
	if !m.Uncertain || len(m.Tags) != 0 {
		t.Fatal("去井号后空白仍成为标签")
	}
}
