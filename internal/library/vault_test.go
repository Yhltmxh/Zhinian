package library

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func putNote(t *testing.T, root, rel, text string) string {
	t.Helper()
	file := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func openNotes(t *testing.T, data, vault string) (*Library, string) {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	d, err := local.OpenWorkspace(data, vault, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Error(err)
		}
	})
	v, err := d.OpenVault("")
	if err != nil {
		t.Fatal(err)
	}
	return New(d, policy.New(d)), v.Identity()
}

func allowNotes(t *testing.T, l *Library, id, key string) string {
	t.Helper()
	h, err := l.policy.Head()
	if err != nil {
		t.Fatal(err)
	}
	r, _, err := l.policy.Decide(t.Context(), policy.LocalCommand{Action: policy.Read, Source: "markdown", Collection: "vault", Records: []string{id}, ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, RequestKey: strings.Repeat(key, 32)})
	if err != nil {
		t.Fatal(err)
	}
	return r.ID
}

func TestScanAndOpenWithoutRewriting(t *testing.T) {
	dir := t.TempDir()
	raw := "\ufeff---\nzn_id: N4\ntags: [TCP]\n---\r\n# 连接管理\r\n\n<!-- 整份只读原件 -->  \n"
	name := putNote(t, dir, "计算机网络/连接.md", raw)
	putNote(t, dir, "计算机网络/配图.png", "不读取附件内容")
	putNote(t, dir, ".obsidian/内部.md", "不能列出")
	putNote(t, dir, "损坏.md", "\xff\xff")
	putNote(t, dir, "空.md", "")
	before, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	l, id := openNotes(t, t.TempDir(), dir)
	for _, grant := range []string{"", "G" + strings.Repeat("3", 64)} {
		if view, err := l.Scan(t.Context(), grant, "", nil); !errors.Is(err, policy.ErrDenied) || len(view.Notes) != 0 {
			t.Fatal("未授权便读取主库", err)
		}
	}
	grant := allowNotes(t, l, id, "1")
	view, err := l.Scan(t.Context(), grant, "", nil)
	if err != nil || len(view.Notes) != 2 || view.Page != nil || view.Skipped != 2 || view.Attachments != 1 {
		t.Fatal("未能按范围查看", err)
	}
	n := view.Notes[1]
	if n.Protection != "unknown" || n.Properties.Title != "连接管理" || n.Path != "计算机网络/连接.md" || len(n.ID) != 64 {
		t.Fatal("自填编号被认领或位置丢失")
	}
	record, err := l.data.ReadSnapshot("library", "L"+id)
	if err != nil || bytes.Contains(record.Body, []byte("整份只读原件")) {
		t.Fatal("身份映射丢失或保留了正文", err)
	}
	page, err := l.Scan(t.Context(), grant, n.ID, nil)
	if err != nil || page.Page == nil || page.Page.Text != raw || page.Page.ID != n.ID {
		t.Fatal("不能按原样阅读", err)
	}
	next, err := l.data.ReadSnapshot("library", "L"+id)
	if err != nil || next.Revision != record.Revision {
		t.Fatal("相同清单重复写入保护记录", err)
	}
	end, err := os.Stat(name)
	if err != nil || !os.SameFile(end, before) || !before.ModTime().Equal(end.ModTime()) || end.Mode() != before.Mode() {
		t.Fatal("读取修改原始文件")
	}
	if _, err := l.Scan(t.Context(), grant, "../../private", nil); !errors.Is(err, ErrChanged) {
		t.Fatal("接受了自选路径", err)
	}
	if err := os.Rename(name, filepath.Join(dir, "改名.md")); err != nil {
		t.Fatal(err)
	}
	if result, err := l.Scan(t.Context(), grant, n.ID, nil); !errors.Is(err, ErrChanged) || result.Page != nil {
		t.Fatal("按过期位置返回原话")
	}
	ready, err := l.Scan(t.Context(), grant, "", nil)
	if err != nil || len(ready.Notes) != 2 || ready.Notes[0].Previous != n.Path || ready.Notes[0].Path != "改名.md" || ready.Missing != 0 {
		t.Fatal("改名丢失历史", err)
	}
}

func TestExternalChangeSurvivesRestartAndRevert(t *testing.T) {
	for _, change := range []string{"tag", "comment", "newline", "bom", "id", "copy", "gone"} {
		t.Run(change, func(t *testing.T) {
			data, dir := t.TempDir(), t.TempDir()
			original := "---\nzn_id: N4\ntags: [TCP]\n---\n# 网络\n验证用正文"
			name := putNote(t, dir, "笔记.md", original)
			var grant, root string
			t.Run("记录助手基线", func(t *testing.T) {
				l, id := openNotes(t, data, dir)
				root = id
				grant = allowNotes(t, l, id, "1")
				report, err := l.Scan(t.Context(), grant, "", nil)
				if err != nil || len(report.Notes) != 1 {
					t.Fatal("初次扫描失败", err)
				}
				// A-06 没有主库写入入口。仅在隔离测试里模拟确有助手回执的初始记录。
				seedAssistant(t, l, id)
				report, err = l.Scan(t.Context(), grant, "", nil)
				if err != nil || report.Notes[0].Protection != "" {
					t.Fatal("基线不连续", err)
				}
				content := original
				switch change {
				case "tag":
					content = strings.Replace(original, "TCP", "传输", 1)
				case "comment":
					content += "\n<!-- 仅加注释 -->"
				case "newline":
					content = strings.ReplaceAll(original, "\n", "\r\n")
				case "bom":
					content = "\ufeff" + original
				case "id":
					content = strings.Replace(original, "zn_id: N4\n", "", 1)
				case "copy":
					putNote(t, dir, "副本.md", original)
				case "gone":
					if err := os.Rename(name, filepath.Join(dir, "暂存.txt")); err != nil {
						t.Fatal(err)
					}
				}
				if content != original {
					putNote(t, dir, "笔记.md", content)
				}
				changed, err := l.Scan(t.Context(), grant, "", nil)
				if err != nil {
					t.Fatal(err)
				}
				if change == "gone" && changed.Missing != 1 || change != "gone" && len(changed.Notes) == 0 {
					t.Fatal("未识别变动")
				}
				for _, item := range changed.Notes {
					if item.Protection == "" || change == "copy" && item.Issue != "duplicate" || change == "id" && item.Issue != "identity" {
						t.Fatal("外改后仍可自动更新", item)
					}
				}
			})
			if change == "gone" {
				if err := os.Rename(filepath.Join(dir, "暂存.txt"), name); err != nil {
					t.Fatal(err)
				}
			} else {
				putNote(t, dir, "笔记.md", original)
			}
			if change == "copy" {
				if err := os.Remove(filepath.Join(dir, "副本.md")); err != nil {
					t.Fatal(err)
				}
			}
			t.Run("改回原件再重启", func(t *testing.T) {
				l, id := openNotes(t, data, dir)
				report, err := l.Scan(t.Context(), grant, "", nil)
				if err != nil || root != id || len(report.Notes) != 1 || report.Notes[0].Protection == "" {
					t.Fatal("重启后自动解除了保护", err)
				}
			})
		})
	}
}

func seedAssistant(t *testing.T, l *Library, id string) {
	t.Helper()
	b, revision, err := l.loadBook(id)
	if err != nil || len(b.Files) != 1 {
		t.Fatal("缺少单份笔记记录", err)
	}
	b.Files[0].Written = b.Files[0].Seen
	b.Files[0].Protection = ""
	body, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.data.SaveSnapshot("library", "L"+id, revision, body); err != nil {
		t.Fatal(err)
	}
}

func TestMissingAndDamagedBook(t *testing.T) {
	dir := t.TempDir()
	putNote(t, dir, "测试.md", "---\nzn_id: N10\n---\n# 笔记")
	for i := range 2 {
		t.Run([]string{"原私有区", "只挂载库"}[i], func(t *testing.T) {
			l, id := openNotes(t, t.TempDir(), dir)
			grant := allowNotes(t, l, id, "1")
			report, err := l.Scan(t.Context(), grant, "", nil)
			if err != nil || len(report.Notes) != 1 || report.Notes[0].Protection != "unknown" {
				t.Fatal("新数据根无法安全重建导航", err)
			}
			b, rev, err := l.loadBook(id)
			if err != nil {
				t.Fatal(err)
			}
			for _, damage := range []func(*book){
				func(b *book) { b.Schema++ },
				func(b *book) { b.Root = strings.Repeat("a", 64) },
				func(b *book) { b.Files = append(b.Files, b.Files[0]) },
				func(b *book) { b.Files[0].Protection = "" },
				func(b *book) { b.Files[0].Issue = "other" },
				func(b *book) { b.Files[0].Protection = "other" },
				func(b *book) { b.Files[0].Seen.Digest = "123" },
				func(b *book) { b.Files[0].Path = "../主库/测试.md" },
				func(b *book) { b.Files[0].Previous = ".obsidian/secret.md" },
				func(b *book) {
					b.Files[0].Written = b.Files[0].Seen
					b.Files[0].Protection = ""
					b.Files[0].Missing = true
				},
			} {
				bad := book{Schema: b.Schema, Root: b.Root, Files: append([]binding(nil), b.Files...)}
				damage(&bad)
				body, err := json.Marshal(bad)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := l.data.SaveSnapshot("library", "L"+id, rev, body); err != nil {
					t.Fatal(err)
				}
				rev++
				if view, err := l.Scan(t.Context(), grant, report.Notes[0].ID, nil); !errors.Is(err, ErrUnavailable) || view.Page != nil || len(view.Notes) > 0 {
					t.Fatal("依据损坏保护表交付原文", err)
				}
			}
		})
	}
}

func TestRevokeAndReselect(t *testing.T) {
	dir := t.TempDir()
	putNote(t, dir, "原样.MD", "只在授权期内阅读")
	l, id := openNotes(t, t.TempDir(), dir)
	grant := allowNotes(t, l, id, "1")
	bad := New(l.data, nil)
	if _, err := bad.Scan(t.Context(), grant, "", nil); !errors.Is(err, policy.ErrDenied) {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := l.Scan(cancelled, grant, "", nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	report, err := l.Scan(t.Context(), grant, "", nil)
	if err != nil || len(report.Notes) != 1 {
		t.Fatal(err)
	}
	token := report.Notes[0].ID
	h, err := l.policy.Head()
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = l.policy.Decide(t.Context(), policy.LocalCommand{Action: policy.Revoke, ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, RequestKey: strings.Repeat("2", 32), Grant: grant})
	if err != nil {
		t.Fatal(err)
	}
	if view, err := l.Scan(t.Context(), grant, token, nil); !errors.Is(err, policy.ErrDenied) || view.Page != nil {
		t.Fatal("已撤权仍可打开正文", err)
	}
	newGrant := allowNotes(t, l, id, "3")
	if view, err := l.Scan(t.Context(), newGrant, token, nil); !errors.Is(err, ErrChanged) || view.Page != nil {
		t.Fatal("重授后可沿用旧选择", err)
	}
}

func TestUnreadableOriginalRetainsHistory(t *testing.T) {
	for _, change := range []string{"换后缀", "损坏编码", "零字节", "超大", "硬链接"} {
		t.Run(change, func(t *testing.T) {
			dir := t.TempDir()
			const text = "---\nzn_id: N4\n---\n# 同号"
			path := putNote(t, dir, "原件.md", text)
			l, id := openNotes(t, t.TempDir(), dir)
			grant := allowNotes(t, l, id, "1")
			if _, err := l.Scan(t.Context(), grant, "", nil); err != nil {
				t.Fatal(err)
			}
			seedAssistant(t, l, id)
			putNote(t, dir, "副本.md", text)
			switch change {
			case "换后缀":
				if err := os.Rename(path, filepath.Join(dir, "原件.txt")); err != nil {
					t.Fatal(err)
				}
			case "损坏编码":
				putNote(t, dir, "原件.md", text+"\xff")
			case "零字节":
				putNote(t, dir, "原件.md", text+"\x00")
			case "硬链接":
				if err := os.Link(path, filepath.Join(dir, "硬链接.md")); err != nil {
					t.Fatal(err)
				}
			case "超大":
				if err := os.Truncate(path, local.SnapshotLimit+1); err != nil {
					t.Fatal(err)
				}
			}
			report, err := l.Scan(t.Context(), grant, "", nil)
			if err != nil || report.Missing != 1 || len(report.Notes) != 1 || report.Notes[0].Issue != "uncertain" || report.Notes[0].Previous != "" {
				t.Fatal("原件仍在，副本借用了历史映射", err)
			}
		})
	}
}
