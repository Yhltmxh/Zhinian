package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func pinFixture(t *testing.T) (*Vault, MarkdownFile, string) {
	t.Helper()
	dir := t.TempDir()
	filename := addFile(t, dir, "主题/笔记.md", []byte("\ufeff---\r\ntitle: 测试\r\n---\r\n正文"))
	v := scanVault(t, dir)
	docs, err := v.Markdown(t.Context())
	if err != nil || len(docs.Files) != 1 {
		t.Fatal("合成主库不可用", err)
	}
	return v, docs.Files[0], filename
}

func TestPinMarkdown(t *testing.T) {
	v, n, file := pinFixture(t)
	p, body, err := v.PinMarkdown(t.Context(), n.Path, n.Base)
	if err != nil || p == nil || !p.Valid() || body != n.Text {
		t.Fatal("未能在原件上固定版本", err)
	}
	if p.Close() != nil || p.Valid() {
		t.Fatal("释放后仍有效")
	}
	if err := os.Rename(file, file+".old"); err != nil {
		t.Fatal("正常释放后仍持有文件", err)
	}
	if err := os.WriteFile(file, []byte(n.Text), 0600); err != nil {
		t.Fatal(err)
	}
	if p, body, err := v.PinMarkdown(t.Context(), n.Path, n.Base); err == nil || p != nil || body != "" {
		t.Fatal("沿用同名同内容的替换文件")
	}
}

func TestPinRejectsChangedSource(t *testing.T) {
	for _, cause := range []string{"body", "moved", "hardlink", "sibling", "other", "cancel"} {
		t.Run(cause, func(t *testing.T) {
			v, n, file := pinFixture(t)
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			var err error
			switch cause {
			case "body":
				err = os.WriteFile(file, []byte(n.Text+"外改"), 0600)
			case "moved":
				err = os.Rename(file, file+".old")
			case "hardlink":
				err = os.Link(file, filepath.Join(filepath.Dir(file), "链接.md"))
			case "sibling":
				n.Path = "../笔记.md"
			case "other":
				n.Base.Digest = digest([]byte("不同"))
			case "cancel":
				stop()
			}
			if err != nil {
				t.Fatal(err)
			}
			if p, s, err := v.PinMarkdown(ctx, n.Path, n.Base); err == nil || p != nil || s != "" || cause == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal("不确定版本仍能交接或错误原因不符")
			}
		})
	}
}
