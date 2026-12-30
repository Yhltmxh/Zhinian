package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

const draftNote = "---\r\nzn_id: N1\r\n---\r\n# TCP 连接\r\n\r\n旧内容。\r\n"
const revisedNote = draftNote + "\r\n新增内容。\r\n"

// 创建独立数据根与同卷的私有合成主库，初始笔记没有来自真实工作区的内容。
func revisionFixture(t *testing.T, root string) (*Vault, Replacement) {
	t.Helper()
	d := own(t, root)
	t.Cleanup(func() { release(t, d) })
	if err := makePrivate(d.root, "vault"); err != nil {
		t.Fatal(err)
	}
	v, err := d.OpenVault("")
	if err != nil {
		t.Fatal(err)
	}
	addFile(t, v.dir.path, "网络/笔记.md", []byte(draftNote))
	list, err := v.Inventory(t.Context())
	if err != nil || len(list.Files) != 1 {
		t.Fatal("缺少原件", err)
	}
	_, before, err := v.ReadFile(t.Context(), list.Files[0])
	if err != nil {
		t.Fatal(err)
	}
	return v, Replacement{
		Operation: "O1", Root: v.Identity(), Note: "N1", Principal: "Local", Decision: "P1",
		Path: list.Files[0].Path(), Before: before, Digest: digest([]byte(revisedNote)),
	}
}

func assertContents(t *testing.T, root, rel, text string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil || string(raw) != text {
		t.Fatalf("没有保留 %s 的预期字节", rel)
	}
}

func TestStageReplacementOutsideBothLibraries(t *testing.T) {
	root := t.TempDir()
	v, w := revisionFixture(t, root)
	s, err := v.dir.data.OpenSources("", true)
	if err != nil {
		t.Fatal(err)
	}
	addFile(t, s.path, "其他.md", []byte("无关阅读版"))
	buf := []byte(revisedNote)
	if _, err := v.StageReplacement(t.Context(), w, buf); err != nil {
		t.Fatal(err)
	}
	clear(buf)
	assertContents(t, v.dir.path, w.Path, draftNote)
	assertContents(t, s.path, "其他.md", "无关阅读版")
	for _, dir := range []*libraryRoot{v.dir, s.libraryRoot} {
		items, err := dir.Inventory(t.Context())
		if err != nil || len(items.Files) != 1 || items.Skipped != 0 {
			t.Fatal("库中出现暂存内容", err)
		}
	}
	work := filepath.Join(root, "private", "history", w.Operation)
	for _, item := range []struct{ name, body string }{{"previous", draftNote}, {"proposal", revisedNote}, {"pending", revisedNote}} {
		assertContents(t, work, item.name, item.body)
	}
	snap, err := v.dir.data.ReadSnapshot("replacements", w.Operation)
	if err != nil || snap.Revision != 2 {
		t.Fatal("未记录意图与暂存证据", err)
	}
	if _, err := v.StageReplacement(t.Context(), w, []byte(revisedNote)); err == nil {
		t.Fatal("同号重复准备")
	}
	changed := w
	changed.Operation = "O2"
	if _, err := v.StageReplacement(t.Context(), changed, []byte(revisedNote)); err == nil {
		t.Fatal("在途目标又接收了第二个意图")
	}
}

func TestRejectUnconfirmedReplacementBeforeStaging(t *testing.T) {
	for _, what := range []string{"cancel", "body", "before", "identity", "root", "decision", "note", "path", "case", "same", "link", "directory", "ordinary", "parent", "occupied"} {
		t.Run(what, func(t *testing.T) {
			root := t.TempDir()
			v, w := revisionFixture(t, root)
			name := filepath.Join(v.dir.path, w.Path)
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			proposal := revisedNote
			switch what {
			case "cancel":
				stop()
			case "body":
				proposal += "未确认"
			case "before":
				w.Before.Digest = digest([]byte("其他"))
			case "identity":
				w.Before.Identity = digest([]byte("其他"))
			case "root":
				w.Root = w.Before.Identity
			case "decision":
				w.Decision = ""
			case "note":
				w.Note = ""
			case "path":
				w.Path = "../private/笔记.md"
			case "case":
				w.Path = "网络/笔记.MD"
			case "same":
				proposal = draftNote
				w.Digest = w.Before.Digest
			case "link":
				if err := os.Link(name, filepath.Join(root, "另一位置.md")); err != nil {
					t.Fatal(err)
				}
			case "directory":
				w.Path = ".obsidian/笔记.md"
			case "ordinary":
				defer recordPermissions(t, name)()
			case "parent":
				addFile(t, v.dir.path, "网络/"+leaseName, nil)
			case "occupied":
				addFile(t, root, "private/history/O1/pending", []byte("无关版本"))
			}
			ready, err := v.StageReplacement(ctx, w, []byte(proposal))
			if ready != nil || err == nil || what == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal("不符合条件仍准备写入", err)
			}
			if _, err := v.dir.data.ReadSnapshot("replacements", w.Operation); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("留下了错误意图", err)
			}
			if what == "occupied" {
				assertContents(t, root, "private/history/O1/pending", "无关版本")
			}
			assertContents(t, v.dir.path, "网络/笔记.md", draftNote)
		})
	}
}

func TestReplacementHoldsLibraryAndHistoryParents(t *testing.T) {
	root := t.TempDir()
	v, w := revisionFixture(t, root)
	rel := "课程/网络/笔记.md"
	addFile(t, v.dir.path, rel, []byte("独立副本"))
	site, err := v.noteSite(rel)
	if err != nil {
		t.Fatal(err)
	}
	defer site.close()
	if err := site.history(w.Operation, true); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"vault/课程/网络", "vault/课程", "private/history/O1", "private/history", "private"} {
		before := filepath.Join(root, name)
		if err := os.Rename(before, before+"-移走"); err == nil {
			t.Fatal("曾经检查过的父目录还能被换走", name)
		}
	}
}

func TestBlockedWhenReplacementRecordIsLost(t *testing.T) {
	for _, scene := range []string{"staged", "moved", "new-number"} {
		t.Run(scene, func(t *testing.T) {
			root := t.TempDir()
			v, w := revisionFixture(t, root)
			ready, err := v.StageReplacement(t.Context(), w, []byte(revisedNote))
			if err != nil {
				t.Fatal(err)
			}
			if scene != "staged" {
				s, err := v.noteSite(w.Path)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.history(w.Operation, false); err != nil {
					t.Fatal(err)
				}
				if err := replaceFile(s.parent, s.name, s.work); err != nil {
					t.Fatal(err)
				}
				if err := s.close(); err != nil {
					t.Fatal(err)
				}
				// 未记回执时，移入目标的正是登记过的暂存实体。改名改编号后仍须核对。
				renamed := "已移动.md"
				if err := os.Rename(filepath.Join(v.dir.path, w.Path), filepath.Join(v.dir.path, renamed)); err != nil {
					t.Fatal(err)
				}
				addFile(t, v.dir.path, renamed, []byte("另一个编号"))
				w.Note, w.Path = "N9", renamed
				w.Before = Baseline{Identity: ready.record.Pending, Digest: digest([]byte("另一个编号"))}
			}
			if scene != "new-number" {
				if err := os.Rename(filepath.Join(root, "private/replacements"), filepath.Join(root, "private/saved")); err != nil {
					t.Fatal(err)
				}
			}
			w.Operation, w.Decision = "O2", "P2"
			if _, err := v.StageReplacement(t.Context(), w, []byte(revisedNote)); err == nil {
				t.Error("未核对先前的操作就再次暂存")
			}
		})
	}
}

// 首次检查完成后立即取消，后续核对不能再把正文留到磁盘上。
type cancelAfterFirstCheck struct {
	context.Context
	cancel context.CancelFunc
}

func (c cancelAfterFirstCheck) Err() error {
	err := c.Context.Err()
	c.cancel()
	return err
}

func TestCancelBeforePrivateHistory(t *testing.T) {
	root := t.TempDir()
	v, w := revisionFixture(t, root)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if ready, err := v.StageReplacement(cancelAfterFirstCheck{ctx, cancel}, w, []byte(revisedNote)); ready != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("执行前的取消没有生效", err)
	}
	if _, err := os.Stat(filepath.Join(root, "private/history", w.Operation)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("执行前取消仍在历史中留下正文")
	}
}
