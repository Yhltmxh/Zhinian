package library

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/archive"
)

func TestCitationsRequireWholePlainLines(t *testing.T) {
	id, version, mark := "C"+strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("f", 64)
	single := "依据 " + id + "@V" + version + "/M2@" + mark
	raw := strings.Join([]string{
		"\ufeff---", "tags: [TCP]", single, "---", "# 笔记", "开头 " + single, "> " + single, "    " + single, "~~~", single, "~~~", "<!--", single, "-->", "%%", single, "%%", "`代码", single, "`", "",
		single + " 续", strings.Replace(single, "/M2", "/M0", 1), strings.Replace(single, "/M2", "/M02", 1), strings.Replace(single, "/M2", "/M4097", 1),
		single + "0", single[:len(single)-1], strings.Replace(single, "@V", "@v", 1),
		"来源《TCP 关闭实验》", single + "  ", strings.Replace(single, "/M2", "/M4096", 1),
	}, "\r\n")
	p := Page{Text: raw}
	refs, limited, err := p.Citations(t.Context())
	expected := archive.Citation{Conversation: id, Version: version, Position: 2, Mark: mark}
	if err != nil || limited || len(refs) != 2 || refs[0] != expected || refs[1].Position != 4096 || p.Text != raw {
		t.Fatal("错误识别正文引用", len(refs), err)
	}
	expected.Position = 4096
	if refs[1] != expected {
		t.Fatal("引用字段未完整保留")
	}
}

func TestCitationsBoundedAndCancelable(t *testing.T) {
	token := strings.Repeat("a", 64)
	line := "依据 C" + token + "@V" + token + "/M1@" + token + "\n"
	for _, n := range []int{1, MaxLinks, MaxLinks + 1} {
		p := Page{Text: strings.Repeat(line, n)}
		refs, limited, err := p.Citations(t.Context())
		if err != nil || limited != (n > MaxLinks) || len(refs) != min(n, MaxLinks) {
			t.Fatal("数量与提示不符", n, err)
		}
		ctx, stop := context.WithCancel(t.Context())
		stop()
		if refs, _, err := p.Citations(ctx); !errors.Is(err, context.Canceled) || len(refs) > 0 {
			t.Fatal("取消后仍交付引用")
		}
	}
}

// 列表内的示例和原文控制符一样没有导航含义。还要确保结束标记后的真实内容仍可定位。
func TestCitationSkipsListExamplesAndHTML(t *testing.T) {
	unit := strings.Repeat("3", 64)
	first := "依据 C" + unit + "@V" + unit + "/M1@" + unit
	second := strings.Replace(first, "/M1@", "/M2@", 1)
	for _, block := range []struct{ begin, end string }{
		{"- ~~~text", "  ~~~"}, {"9) ```go\n", "   ```"}, {"10. ~~~~", "    ~~~~"}, {"- - ~~~", "    ~~~"},
		{"<pre><code>", "</code></pre>"}, {"<CODE class=\"lang\">", "</code >"}, {"<pre title='>'>", "</PRE>"},
		{"<script>", "</script>"}, {"<textarea>", "</textarea>"}, {"<!--\n<pre>", "</pre>\n-->"},
	} {
		p := Page{Text: block.begin + "\n  " + first + "\n  #示例 [[示例]]\n" + block.end + "\n\n# 真实\n#记录\n" + second}
		refs, _, err := p.Citations(t.Context())
		if err != nil || len(refs) != 1 || refs[0].Position != 2 {
			t.Errorf("未分清 %q 里的示例和正文依据", block.begin)
		}
		props := metadata("a.md", p.Text)
		if props.Title != "真实" || strings.Join(props.Tags, ",") != "记录" {
			t.Errorf("从 %q 里的示例生成属性或漏掉正文", block.begin)
		}
		for line := range prose(p.Text, 0) {
			if strings.Contains(line, "[[示例]]") {
				t.Errorf("未排除 %q 中的示例链接", block.begin)
			}
		}
	}
}
