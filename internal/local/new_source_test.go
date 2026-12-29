package local

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var originalText = []byte("# 合成原文\n\n## 用户\n\n测试内容。\n")

func openForWrite(t *testing.T, dir string) (*Sources, SourceWrite) {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	d := own(t, dir)
	t.Cleanup(func() { release(t, d) })
	s, err := d.OpenSources("", true)
	if err != nil {
		t.Fatal(err)
	}
	return s, SourceWrite{Operation: "O1", Root: s.Identity(), Record: digest([]byte("合成记录")), Path: "example/C1/对话.md"}
}

func assertText(t *testing.T, path string, expected []byte) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(b, expected) {
		t.Fatal("文件内容变化或丢失")
	}
}

func TestNewSourcePublishedOnce(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "sources", "example", "C1", "对话.md")
	var w SourceWrite
	t.Run("只登记意图并暂存", func(t *testing.T) {
		s, write := openForWrite(t, dir)
		w = write
		if _, err := s.PublishNew(w, originalText, "G1"); err == nil {
			t.Fatal("没有意图就新建了文件")
		}
		if err := s.StageNew(w, originalText); err != nil {
			t.Fatal(err)
		}
		if items, err := os.ReadDir(filepath.Dir(target)); err != nil || len(items) != 0 {
			t.Fatal("库内出现了临时文件")
		}
		if files, err := os.ReadDir(filepath.Join(dir, "private", "staging")); err != nil || len(files) != 1 {
			t.Fatal("没有独立暂存")
		}
		if _, err := s.data.ReadSnapshot("writes", w.Operation); err != nil {
			t.Fatal("缺少写入意图")
		}
	})
	var first Baseline
	t.Run("重开后发布", func(t *testing.T) {
		s, _ := openForWrite(t, dir)
		if err := s.StageNew(w, originalText); err != nil {
			t.Fatal(err)
		}
		b, err := s.PublishNew(w, originalText, "G1")
		if err != nil || len(b.Identity) != 64 || b.Digest != digest(originalText) {
			t.Fatal("未取得发布基线", err)
		}
		first = b
		assertText(t, target, originalText)
		if items, err := os.ReadDir(filepath.Join(dir, "private", "staging")); err != nil || len(items) != 0 {
			t.Fatal("发布后残留暂存")
		}
	})
	s, _ := openForWrite(t, dir)
	if err := s.StageNew(w, originalText); err != nil {
		t.Fatal(err)
	}
	if again, err := s.PublishNew(w, originalText, "G2"); err != nil || again != first {
		t.Fatal("重复写入或未取得同一回执", err)
	}
	if base, grant, err := s.data.Publication(w, originalText); err != nil || grant != "G1" || base != first {
		t.Fatal("重放改变了实际决定", err)
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := s.StageNew(w, originalText); !errors.Is(err, ErrSourceConflict) {
		t.Fatal("已发布后删除的文件又被当成半成品", err)
	}
	if _, err := s.PublishNew(w, originalText, "G1"); !errors.Is(err, ErrSourceConflict) {
		t.Fatal("用户删除后自动补写", err)
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("擅自恢复了文件")
	}
}

func TestNewSourceRejectsChange(t *testing.T) {
	for _, test := range []string{"先有同名", "最后一刻新增", "同字节冒名", "改换父目录", "改动暂存", "暂存硬链接", "暂存丢失"} {
		t.Run(test, func(t *testing.T) {
			dir := t.TempDir()
			s, w := openForWrite(t, dir)
			path := filepath.Join(dir, "sources", w.Path)
			folder := filepath.Dir(path)
			manual := []byte("人工内容")
			if test == "先有同名" {
				if err := os.MkdirAll(folder, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, manual, 0600); err != nil {
					t.Fatal(err)
				}
				if err := s.StageNew(w, originalText); !errors.Is(err, ErrSourceConflict) {
					t.Fatal("同名未隔离", err)
				}
				assertText(t, path, manual)
				return
			}
			if err := s.StageNew(w, originalText); err != nil {
				t.Fatal(err)
			}
			area := filepath.Join(dir, "private", "staging")
			files, err := os.ReadDir(area)
			if err != nil || len(files) != 1 {
				t.Fatal("暂存未就绪", err)
			}
			stage := filepath.Join(area, files[0].Name())
			var want []byte
			switch test {
			case "最后一刻新增", "同字节冒名":
				want = manual
				if test == "同字节冒名" {
					want = originalText
				}
				if err := os.WriteFile(path, want, 0600); err != nil {
					t.Fatal(err)
				}
			case "改换父目录":
				if err := os.Rename(folder, folder+"2"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(folder, 0700); err != nil {
					t.Fatal(err)
				}
			case "改动暂存":
				if err := os.WriteFile(stage, manual, 0600); err != nil {
					t.Fatal(err)
				}
			case "暂存硬链接":
				if err := os.Link(stage, filepath.Join(dir, "other")); err != nil {
					t.Fatal(err)
				}
			case "暂存丢失":
				if err := os.Remove(stage); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.PublishNew(w, originalText, "G1"); !errors.Is(err, ErrSourceConflict) {
				t.Fatal("没有识别现场冲突", err)
			}
			if err := s.StageNew(w, originalText); !errors.Is(err, ErrSourceConflict) {
				t.Fatal("重交覆盖冲突", err)
			}
			if want != nil {
				assertText(t, path, want)
			} else if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("意外创建了文件")
			}
			if test == "改动暂存" {
				assertText(t, stage, manual)
			}
		})
	}
}

func TestNewSourceScope(t *testing.T) {
	dir := t.TempDir()
	s, w := openForWrite(t, dir)
	for _, path := range []string{"../C1/对话.md", "example/../对话.md", "example/C1/.obsidian", "example/C1/..md", "example/C1/CON.md", "example/C1/a.md:b", "example/C1/对话.md ", "example/C1/1.html", "C:/C1/对话.md", "example\\C1\\对话.md", "/example/C1/对话.md"} {
		bad := w
		bad.Path = path
		if err := s.StageNew(bad, originalText); err == nil {
			t.Fatal("非法路径进入归档")
		}
	}
	wrong := w
	wrong.Root = strings.Repeat("1", 64)
	if err := s.StageNew(wrong, originalText); err == nil {
		t.Fatal("跨库接受意图")
	}
	if err := s.StageNew(w, originalText); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*SourceWrite){
		func(v *SourceWrite) { v.Path = "example/C1/V2.md" }, func(v *SourceWrite) { v.Record = strings.Repeat("1", 64) }, func(v *SourceWrite) { v.Root = strings.Repeat("2", 64) },
	} {
		other := w
		change(&other)
		if err := s.StageNew(other, originalText); err == nil {
			t.Fatal("按原意图改参暂存")
		}
		if _, err := s.PublishNew(other, originalText, "G1"); err == nil {
			t.Fatal("按原意图改参发布")
		}
	}
	if _, err := s.PublishNew(w, []byte("另一份"), "G1"); err == nil {
		t.Fatal("内容与当初不一致")
	}
}

func TestNewSourceRejectsJunction(t *testing.T) {
	dir := t.TempDir()
	s, w := openForWrite(t, dir)
	if err := os.Mkdir(filepath.Join(dir, "outside"), 0700); err != nil {
		t.Fatal(err)
	}
	makeAlias(t, filepath.Join(dir, "sources"), "example", filepath.Join("..", "outside"))
	if err := s.StageNew(w, originalText); err == nil {
		t.Fatal("经过子目录联接写入")
	}
	if files, err := os.ReadDir(filepath.Join(dir, "outside")); err != nil || len(files) > 0 {
		t.Fatal("向库外写入")
	}
}

func TestAlongsidePublication(t *testing.T) {
	dir := t.TempDir()
	s, w := openForWrite(t, dir)
	next := w
	next.Alongside, next.Operation, next.Path = w.Operation, "O2", "example/C1/V2.md"
	denied := func(n SourceWrite) {
		t.Helper()
		if err := s.StageNew(n, originalText); err == nil || !s.data.UnusedWrite(n.Operation) {
			t.Fatal("未确认同目录就登记了增量")
		}
	}
	denied(next)
	if err := s.StageNew(w, originalText); err != nil {
		t.Fatal(err)
	}
	denied(next)
	if _, err := s.PublishNew(w, originalText, "G1"); err != nil {
		t.Fatal(err)
	}
	other := next
	other.Path = "example/C2/V2.md"
	denied(other)
	if err := s.StageNew(next, originalText); err != nil {
		t.Fatal(err)
	}
	// 两级目录本身仍在，但首份的文件回执在最终提交前移走，不能沿用暂存时的结论。
	if err := os.Rename(filepath.Join(dir, "private", "writes", w.Operation), filepath.Join(dir, "移走回执")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishNew(next, originalText, "G2"); !errors.Is(err, ErrSourceConflict) {
		t.Fatal("未在最终提交前核实同目录的依据")
	}
	if _, err := os.Stat(filepath.Join(dir, "sources", next.Path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("未确认首份的文件回执就发布")
	}
}
