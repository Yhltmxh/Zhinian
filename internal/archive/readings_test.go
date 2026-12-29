package archive

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func permitDisk(t *testing.T, a *Archive, root, key string) string {
	t.Helper()
	return permitRecord(t, a, policy.Read, Ref{Source: "markdown", Collection: "sources"}, root, key)
}

func TestSeparateReadingCopies(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	in := chatInput()
	a := openArchive(t, dir)
	first, r := saveVersion(t, a, in, "1")
	private := permit(t, a, policy.Read, first, "2")
	for _, g := range []string{"", private, r.Grant} {
		if disk, err := a.Readings(ctx, g); !errors.Is(err, policy.ErrDenied) || len(disk.Set.Files) > 0 {
			t.Fatal("保存或证据阅读许可用于整库", err)
		}
	}
	grant := permitDisk(t, a, r.Root, "3")
	rescind(t, a, private, "4")
	disk, err := a.Readings(ctx, grant)
	if err != nil || len(disk.Marks) != 1 || disk.Marks[0] != (ReadingMark{Scope: first.Scope()}) || disk.Root != r.Root || disk.Set.Files[0].Path != first.path() {
		t.Fatal("没有按发布基线找到原件", err)
	}
	if _, err := a.Read(ctx, first); !errors.Is(err, policy.ErrDenied) {
		t.Fatal("目录查看可读取私有证据")
	}
	body, err := json.Marshal(disk)
	if err == nil && string(body) != "{}" {
		t.Fatal("可以直接序列化所有原文")
	}
	path := filepath.Join(dir, "sources", first.path())
	annotated := disk.Set.Files[0].Text + "\n<!-- 私人批注 -->\n"
	if err := os.WriteFile(path, []byte(annotated), 0600); err != nil {
		t.Fatal(err)
	}
	next, _ := saveVersion(t, a, extend(in, "后来补充的内容"), "5")
	found, err := a.Readings(ctx, grant)
	if err != nil || len(found.Marks) != 2 || found.Missing != 0 {
		t.Fatal("未同时保留两份", err)
	}
	for i, m := range found.Marks {
		switch m.Scope {
		case first.Scope():
			if m.Protection != "edited" || found.Set.Files[i].Text != annotated {
				t.Fatal("旧批注未保护")
			}
		case next.Scope():
			if m.Protection != "" || strings.Contains(found.Set.Files[i].Text, "私人批注") {
				t.Fatal("阅读版批注混入追加")
			}
		default:
			t.Fatal("版本映射出错")
		}
	}
	permit(t, a, policy.Read, first, "6")
	original, err := a.Read(ctx, first)
	if err != nil || original.Input.Messages[0].Text != in.Messages[0].Text || original.Ref != first {
		t.Fatal("批注替代了原话", err)
	}
	rescind(t, a, grant, "7")
	if after, err := a.Readings(ctx, grant); !errors.Is(err, policy.ErrDenied) || len(after.Set.Files) != 0 {
		t.Fatal("撤权后泄露磁盘内容")
	}
	if _, err := a.Read(ctx, first); err != nil {
		t.Fatal("撤目录权限时误撤私有读权")
	}
}

func TestMovedReadingAndCopy(t *testing.T) {
	dir := t.TempDir()
	var original string
	var ref Ref
	var grant string
	moved := filepath.Join(dir, "sources", "改名.md")
	t.Run("改名和手动更改后复原", func(t *testing.T) {
		a := openArchive(t, dir)
		r, x := saveVersion(t, a, chatInput(), "1")
		ref = r
		grant = permitDisk(t, a, x.Root, "2")
		path := filepath.Join(dir, "sources", ref.path())
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		original = string(raw)
		if err := os.Rename(path, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(moved, []byte(original+"\n#仅标签"), 0600); err != nil {
			t.Fatal(err)
		}
		disk, err := a.Readings(t.Context(), grant)
		if err != nil || len(disk.Marks) != 1 || disk.Marks[0] != (ReadingMark{Scope: ref.Scope(), Previous: ref.path(), Protection: "edited"}) {
			t.Fatal("无法定位已修改的阅读版", err)
		}
		if err := os.WriteFile(moved, raw, 0600); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("重启不解除保护", func(t *testing.T) {
		a := openArchive(t, dir)
		disk, err := a.Readings(t.Context(), grant)
		if err != nil || len(disk.Marks) != 1 || disk.Marks[0].Protection != "edited" {
			t.Fatal("重启清掉了保护", err)
		}
		duplicate := filepath.Join(dir, "sources", ref.path())
		if err := os.WriteFile(duplicate, []byte(original), 0600); err != nil {
			t.Fatal(err)
		}
		both, err := a.Readings(t.Context(), grant)
		if err != nil || len(both.Marks) != 2 || both.Missing != 0 {
			t.Fatal("没有发现重号", err)
		}
		for _, m := range both.Marks {
			if m.Scope != "" || m.Issue != "duplicate" || m.Protection == "" {
				t.Fatal("同号文件自动关联")
			}
		}
		if err := os.Remove(moved); err != nil {
			t.Fatal(err)
		}
		remaining, err := a.Readings(t.Context(), grant)
		if err != nil || remaining.Missing != 1 || len(remaining.Marks) != 1 || remaining.Marks[0].Scope != "" || remaining.Marks[0].Protection == "" || remaining.Marks[0].Issue == "" {
			t.Fatal("同名同字节副本夺取发布回执", err)
		}
		assertBytes, err := os.ReadFile(duplicate)
		if err != nil || string(assertBytes) != original {
			t.Fatal("查看时改动副本", err)
		}
	})
}

func TestForeignReadingIsNeverEvidence(t *testing.T) {
	dir := t.TempDir()
	a := openArchive(t, dir)
	ref, r := saveVersion(t, a, chatInput(), "1")
	grant := permitDisk(t, a, r.Root, "2")
	foreign := filepath.Join(dir, "sources", "外部.md")
	if err := os.WriteFile(foreign, []byte("# 用户复制进来的 Markdown"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sources", ref.path())
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	body = []byte(strings.ReplaceAll(string(body), ref.Version, strings.Repeat("9", 64)))
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	view, err := a.Readings(t.Context(), grant)
	if err != nil || len(view.Marks) != 2 {
		t.Fatal("没有列出两份磁盘原文", err)
	}
	for i, m := range view.Marks {
		if m.Scope != "" || m.Protection == "" {
			t.Fatal("身份不明却给了自动关联")
		}
		if view.Set.Files[i].Path == ref.path() && m.Issue != "identity" {
			t.Fatal("未指出版本标识被改动")
		}
	}
	table, err := a.data.ReadSnapshot("readings", "L"+r.Root)
	if err != nil || strings.Contains(string(table.Body), "外部") || strings.Contains(string(table.Body), "Markdown") {
		t.Fatal("保护表抄录了正文或标题", err)
	}
	_, err = a.data.SaveSnapshot("readings", "L"+r.Root, table.Revision, []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	if bad, err := a.Readings(t.Context(), grant); !errors.Is(err, ErrUnverified) || len(bad.Set.Files) > 0 {
		t.Fatal("归属表损坏后仍交付", err)
	}
}

func TestMissingReadingHistoryDoesNotUndoProtection(t *testing.T) {
	dir := t.TempDir()
	a := openArchive(t, dir)
	ref, r := saveVersion(t, a, chatInput(), "1")
	g := permitDisk(t, a, r.Root, "2")
	name := filepath.Join(dir, "sources", ref.path())
	raw, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, append(raw, []byte("\n#标签")...), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Readings(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "private", "readings", "L"+r.Root), filepath.Join(dir, "移出旧表")); err != nil {
		t.Fatal(err)
	}
	view, err := a.Readings(t.Context(), g)
	if err != nil || len(view.Marks) != 1 || view.Marks[0].Protection != "unknown" {
		t.Fatal("缺少保护历史时当成从未人工编辑", err)
	}
	next, _ := saveVersion(t, a, extend(chatInput(), "新的增量"), "3")
	again, err := a.Readings(t.Context(), g)
	if err != nil || len(again.Marks) != 2 {
		t.Fatal(err)
	}
	want := map[string]string{ref.Scope(): "unknown", next.Scope(): ""}
	for _, m := range again.Marks {
		if reason, ok := want[m.Scope]; !ok || reason != m.Protection {
			t.Fatal("新增回执覆盖保护历史或串用其他版本的保护")
		}
		delete(want, m.Scope)
	}
}

func TestDuplicateReadingAfterAddedHeader(t *testing.T) {
	dir := t.TempDir()
	a := openArchive(t, dir)
	ref, r := saveVersion(t, a, chatInput(), "1")
	grant := permitDisk(t, a, r.Root, "2")
	body, err := os.ReadFile(filepath.Join(dir, "sources", ref.path()))
	if err != nil {
		t.Fatal(err)
	}
	copy := append([]byte("\ufeff---\r\ntags: [复制]\r\n---\r\n"), body...)
	if err := os.WriteFile(filepath.Join(dir, "sources", "副本.md"), copy, 0600); err != nil {
		t.Fatal(err)
	}
	view, err := a.Readings(t.Context(), grant)
	if err != nil || len(view.Marks) != 2 {
		t.Fatal(err)
	}
	for _, item := range view.Marks {
		if item.Scope != "" || item.Issue != "duplicate" || item.Protection == "" {
			t.Fatal("属性区掩盖了同号阅读版")
		}
	}
}

func TestReadingHeaderWhitespace(t *testing.T) {
	in := chatInput()
	ref := mustRef(t, in)
	original := string(readingCopy(in, ref, currentSchema, nil))
	for _, header := range []string{"\n", "---\ntags: [网络]\n---\n \r\n\r\n", "\ufeff---\r\ntags: [原文]\r\n---\r\n\r\n"} {
		if readingHint(header+original) != ref.Scope() {
			t.Error("属性区后的空行影响定位")
		}
	}
	if readingHint("手写的笔记\n"+original) != "" || readingHint(strings.Repeat("\n", 65537)+original) != "" {
		t.Error("在正文中搜索了身份线索")
	}
}

func TestFirstFormatDuplicate(t *testing.T) {
	dir := t.TempDir()
	a := openArchive(t, dir)
	in := chatInput()
	ref := mustRef(t, in)
	req := request(t, a, in, "1")
	prior := evidence{Schema: 1, Ref: ref, Input: in, Write: ref.write(req.Root, false)}
	if err := a.persist(prior, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Save(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	grant := permitDisk(t, a, req.Root, "2")
	if err := os.WriteFile(filepath.Join(dir, "sources", "原样复制.md"), prior.body(), 0600); err != nil {
		t.Fatal(err)
	}
	both, err := a.Readings(t.Context(), grant)
	if err != nil || len(both.Marks) != 2 {
		t.Fatal(err)
	}
	for _, m := range both.Marks {
		if m.Scope != "" || m.Issue != "duplicate" || m.Protection == "" {
			t.Fatal("旧版原样复制未挂起关联")
		}
	}
}
