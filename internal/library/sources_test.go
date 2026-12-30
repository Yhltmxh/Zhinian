package library

import (
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/archive"
	"github.com/Yhltmxh/Zhinian/internal/local"
)

func TestReadingTitlePreservesManualProperties(t *testing.T) {
	const title = "原始教学 &copy; 与 &#60;"
	for _, tc := range []struct {
		text, want string
	}{
		{"# 合成 &#38; 标题", "合成 & 标题"},
		{"---\ntitle: '" + title + "'\n---\n# 合成 &#38; 标题", title},
		{"# &#160;", "&#160;"},
		{"# 标题 &copy;", "标题 &copy;"},
	} {
		f := local.MarkdownFile{Path: "文件.md", Text: tc.text}
		r := archive.Readings{Set: local.MarkdownSet{Files: []local.MarkdownFile{f}}, Marks: []archive.ReadingMark{{Scope: "已有回执"}}}
		v, _, err := SourceView(t.Context(), r, "授权", "", nil)
		if err != nil || len(v.Notes) != 1 || v.Notes[0].Properties.Title != tc.want {
			t.Errorf("未区分原有标题和属性，期望 %q", tc.want)
		}
	}
}
