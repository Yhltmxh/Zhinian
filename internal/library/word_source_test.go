package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func TestWordSourceRecheck(t *testing.T) {
	dir := t.TempDir()
	putNote(t, dir, "样本.md", "---\ntitle: 标题\n---")
	l, root := openNotes(t, t.TempDir(), dir)
	ctx := t.Context()
	read := allowNotes(t, l, root, "1")
	v, err := l.Scan(ctx, read, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	source, err := l.PinWordSource(ctx, read, v.Notes[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	field := source.Fields(policy.Status{})[0].ID
	allowNotes(t, l, root, "2")
	h, err := l.policy.Head()
	if err != nil {
		t.Fatal(err)
	}
	cmd := policy.LocalCommand{Action: policy.Read, RequestKey: strings.Repeat("a", 32), ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision}
	if _, err := source.AllowField(ctx, cmd, field); err == nil {
		t.Fatal("旧主库读权仍可批准用途")
	}
}

func TestWordMovedDirectory(t *testing.T) {
	for _, observed := range []string{"check", "scan"} {
		t.Run(observed, func(t *testing.T) {
			root := t.TempDir()
			file := putNote(t, root, "主题/笔记.md", "---\ntitle: 标题\n---")
			l, id := openNotes(t, t.TempDir(), root)
			ctx := t.Context()
			read := allowNotes(t, l, id, "1")
			choice := func() string {
				t.Helper()
				v, err := l.Scan(ctx, read, "", nil)
				if err != nil {
					t.Fatal(err)
				}
				for _, n := range v.Notes {
					if n.Path == "主题/笔记.md" {
						return n.ID
					}
				}
				t.Fatal("缺少笔记")
				return ""
			}
			field := func(note string) string {
				t.Helper()
				s, err := l.PinWordSource(ctx, read, note)
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				return s.Fields(policy.Status{})[0].ID
			}
			note := choice()
			first := field(note)
			putNote(t, root, "主题/另一篇.md", "不同原件")
			if first != field(choice()) {
				t.Fatal("无关笔记使选择失效")
			}
			parent := filepath.Dir(file)
			if err := os.Rename(parent, parent+"2"); err != nil {
				t.Fatal(err)
			}
			if observed == "check" {
				if source, err := l.PinWordSource(ctx, read, note); err == nil {
					source.Close()
					t.Fatal("未发现整目录移动")
				}
			} else if _, err := l.Scan(ctx, read, "", nil); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(parent+"2", parent); err != nil {
				t.Fatal(err)
			}
			if first == field(choice()) {
				t.Fatal("父目录移回后错误恢复旧字段授权")
			}
		})
	}
}
