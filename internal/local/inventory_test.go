package local

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func scanVault(t *testing.T, dir string) *Vault {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	d := own(t, t.TempDir())
	t.Cleanup(func() { release(t, d) })
	v, err := d.OpenVault(dir)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func addFile(t *testing.T, root, rel string, text []byte) string {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, text, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestInventoryReadsExactBytes(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "notes")
	raw := []byte("\xef\xbb\xbf# 中文标题\r\n\r\n批注  \r\n")
	path := addFile(t, dir, "网络/连接.MD", raw)
	addFile(t, dir, "网络/图 1.png", []byte{0, 1, 2})
	addFile(t, dir, "空.md", nil)
	addFile(t, dir, ".Obsidian/收藏.md", []byte("不访问"))
	addFile(t, dir, "网络/.obsidian/plugins/a.md", []byte("未接管"))
	addFile(t, dir, ".hidden", []byte("隐藏"))
	other := addFile(t, base, "external/item.md", []byte("库外"))
	makeAlias(t, dir, "旧链接", filepath.Join("..", "external"))
	if err := os.Link(other, filepath.Join(dir, "硬链接.md")); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	v := scanVault(t, dir)
	report, err := v.Inventory(t.Context())
	if err != nil || len(report.Files) != 3 || report.Skipped != 5 {
		t.Fatal("清单越界或遗漏", len(report.Files), report.Skipped, err)
	}
	names := []string{}
	var note LibraryFile
	for _, f := range report.Files {
		names = append(names, f.Path())
		if f.Path() == "网络/连接.MD" {
			note = f
		}
	}
	if !slices.Equal(names, []string{"空.md", "网络/图 1.png", "网络/连接.MD"}) {
		t.Fatal("相对路径不稳定")
	}
	b, proof, err := v.ReadFile(t.Context(), note)
	if err != nil || !bytes.Equal(b, raw) || len(proof.Identity) != 64 || proof.Digest != digest(raw) || int64(len(b)) != note.Size() {
		t.Fatal("读取丢失 BOM、换行或文件基线", err)
	}
	now, err := os.Stat(path)
	if err != nil || !os.SameFile(now, before) || now.Mode() != before.Mode() || !now.ModTime().Equal(before.ModTime()) {
		t.Fatal("发现改动了源文件")
	}
	if err := os.Rename(path, filepath.Join(dir, "迁移.md")); err != nil {
		t.Fatal(err)
	}
	more, err := v.Inventory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range more.Files {
		if f.Path() == "迁移.md" {
			if _, p, err := v.ReadFile(t.Context(), f); err != nil || p != proof {
				t.Fatal("同库移动后身份改变", err)
			}
			return
		}
	}
	t.Fatal("未发现移动的文件")
}

func TestInventoryRejectsStaleOrForeignFile(t *testing.T) {
	for _, change := range []string{"other", "file", "parent", "alias", "link", "growth", "cancel", "empty"} {
		t.Run(change, func(t *testing.T) {
			dir := t.TempDir()
			path := addFile(t, dir, "网络/笔记.md", originalText)
			v := scanVault(t, dir)
			report, err := v.Inventory(t.Context())
			if err != nil || len(report.Files) != 1 {
				t.Fatal("枚举失败", err)
			}
			f := report.Files[0]
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			switch change {
			case "other":
				other := t.TempDir()
				addFile(t, other, "网络/笔记.md", originalText)
				v = scanVault(t, other)
			case "file":
				if err := os.Rename(path, filepath.Join(dir, "移走.md")); err != nil {
					t.Fatal(err)
				}
				addFile(t, dir, "网络/笔记.md", originalText)
			case "parent", "alias":
				if err := os.Rename(filepath.Dir(path), filepath.Join(dir, "原目录")); err != nil {
					t.Fatal(err)
				}
				if change == "parent" {
					if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(filepath.Join(dir, "原目录", "笔记.md"), path); err != nil {
						t.Fatal(err)
					}
				} else {
					makeAlias(t, dir, "网络", "原目录")
				}
			case "link":
				if err := os.Link(path, filepath.Join(dir, "副本.md")); err != nil {
					t.Fatal(err)
				}
			case "growth":
				addFile(t, dir, "网络/笔记.md", append(slices.Clone(originalText), '!'))
			case "cancel":
				stop()
			case "empty":
				f = LibraryFile{}
			}
			if b, p, err := v.ReadFile(ctx, f); err == nil || len(b) != 0 || p != (Baseline{}) {
				t.Fatal("错误地沿用已失效的条目")
			}
		})
	}
}

func TestInventoryLimitsAndCancel(t *testing.T) {
	dir := t.TempDir()
	addFile(t, dir, "大.md", make([]byte, SnapshotLimit+1))
	v := scanVault(t, dir)
	result, err := v.Inventory(t.Context())
	if err != nil || len(result.Files) != 1 {
		t.Fatal("不能列超限文件的元数据", err)
	}
	if b, _, err := v.ReadFile(t.Context(), result.Files[0]); !errors.Is(err, ErrScanLimit) || len(b) != 0 {
		t.Fatal("未限制读入量", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r, err := v.Inventory(ctx); !errors.Is(err, context.Canceled) || len(r.Files) != 0 {
		t.Fatal("没有响应取消", err)
	}
	addFile(t, dir, strings.Repeat("a/", 33)+"test.md", nil)
	if r, err := v.Inventory(t.Context()); !errors.Is(err, ErrScanLimit) || len(r.Files) != 0 {
		t.Fatal("深度超限仍交付不完整清单", err)
	}
}

func TestInventoryIgnoresOtherPrivateData(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	other := filepath.Join(dir, "旧数据")
	d := own(t, other)
	release(t, d)
	addFile(t, other, "private/files/内部.md", originalText)
	addFile(t, dir, ".obsidian/sub/工作区.md", originalText)
	addFile(t, dir, "保留.md", originalText)
	for _, rel := range []string{"旧数据", "旧数据/private", "旧数据/private/files", ".obsidian", ".obsidian/sub"} {
		d := own(t, t.TempDir())
		_, err := d.OpenVault(filepath.Join(dir, rel))
		release(t, d)
		if err == nil {
			t.Error("允许把设置或私有区指定为主库", rel)
		}
	}
	report, err := scanVault(t, dir).Inventory(t.Context())
	if err != nil || len(report.Files) != 1 || report.Files[0].Path() != "保留.md" {
		t.Fatal("递归进入历史数据根或工作区", len(report.Files), err)
	}
}

func TestInventoryCapsEnumeration(t *testing.T) {
	dir := t.TempDir()
	addFile(t, dir, "1.md", nil)
	addFile(t, dir, "2.md", nil)
	root := testRoot(t, dir)
	left := 1
	if entries, err := readEntries(t.Context(), root, &left); !errors.Is(err, ErrScanLimit) || len(entries) > 0 {
		t.Fatal("已经超限，不能只漏掉最后一项", err)
	}
}

func TestInventoryRequiresExactCaseAfterRename(t *testing.T) {
	for _, folder := range []bool{false, true} {
		dir := t.TempDir()
		file := addFile(t, dir, "TCP/Flow.md", originalText)
		v := scanVault(t, dir)
		list, err := v.Inventory(t.Context())
		if err != nil || len(list.Files) != 1 {
			t.Fatal("缺少待核对的条目", err)
		}
		from, to, want := file, filepath.Join(dir, "TCP", "flow.md"), "TCP/flow.md"
		if folder {
			from, to, want = filepath.Dir(file), filepath.Join(dir, "tcp"), "tcp/Flow.md"
		}
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
		if body, _, err := v.ReadFile(t.Context(), list.Files[0]); err == nil || body != nil {
			t.Errorf("沿用了已经更名的路径 %s", want)
		}
		fresh, err := v.Inventory(t.Context())
		if err != nil || len(fresh.Files) != 1 || fresh.Files[0].Path() != want {
			t.Fatal("无法按新名称发现条目", err)
		}
		if body, _, err := v.ReadFile(t.Context(), fresh.Files[0]); err != nil || !bytes.Equal(body, originalText) {
			t.Fatal("没有按实际大小写读入", err)
		}
	}
}
