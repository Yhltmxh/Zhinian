package local

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// 会话目录也不能建在已移出资料库的外层目录中，哪怕还没生成正文。
func TestNewSourceMovedBeforeMkdir(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "演示")
	s, _ := openForWrite(t, root)
	if err := s.root.Mkdir("example", 0700); err != nil {
		t.Fatal(err)
	}
	parent, err := s.root.OpenRoot("example")
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	outside := filepath.Join(base, "移走")
	if err := os.Rename(filepath.Join(root, "sources", "example"), outside); err != nil {
		t.Fatal(err)
	}
	if created, _, err := s.descend(parent, "C1", true); err == nil {
		created.Close()
		t.Error("未拒绝移动后的目录")
	}
	if _, err := os.Lstat(filepath.Join(outside, "C1")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("在资料库范围外建立了目录")
	}
}

// Linux 允许移动打开的目录。把外改放在暂存复读与改名之间，不依赖时序或机器快慢。
func TestNewSourceMovedDuringProof(t *testing.T) {
	for _, change := range []string{"移出会话", "重建同名会话", "外层换名后放回原会话", "移走暂存目录"} {
		t.Run(change, func(t *testing.T) {
			base := t.TempDir()
			root := filepath.Join(base, "数据")
			s, w := openForWrite(t, root)
			if err := s.StageNew(w, originalText); err != nil {
				t.Fatal(err)
			}
			c, err := s.creation(w, originalText)
			if err != nil {
				t.Fatal(err)
			}
			dir, id, err := s.folder(w, false)
			if err != nil || id != c.Folder {
				t.Fatal("未取得原目录", err)
			}
			defer dir.Close()
			area, err := s.data.area("staging", false)
			if err != nil {
				t.Fatal(err)
			}
			defer area.Close()
			if p, err := proofOf(area, c.Temp, c.Size, true); err != nil || p != c.baseline() {
				t.Fatal("暂存复读失败", err)
			}
			target := filepath.Join(root, "sources", w.Path)
			session := filepath.Dir(target)
			parent := filepath.Dir(session)
			stage := filepath.Join(root, "private", "staging")
			moved := filepath.Join(base, "移出范围")
			before := filepath.Join(stage, c.Temp)
			rename := func(a, b string) {
				t.Helper()
				if err := os.Rename(a, b); err != nil {
					t.Fatal(err)
				}
			}
			create := func(p string) {
				t.Helper()
				if err := os.Mkdir(p, 0700); err != nil {
					t.Fatal(err)
				}
			}
			switch change {
			case "移出会话":
				rename(session, moved)
			case "重建同名会话":
				rename(session, moved)
				create(session)
			case "外层换名后放回原会话":
				rename(parent, moved)
				create(parent)
				rename(filepath.Join(moved, filepath.Base(session)), session)
			case "移走暂存目录":
				rename(stage, moved)
				create(stage)
				before = filepath.Join(moved, c.Temp)
			}
			if _, err := s.publishReady(c, dir, area, "G1"); !errors.Is(err, ErrSourceConflict) {
				t.Errorf("未拒绝目录移位，返回 %v", err)
			}
			for _, name := range []string{target, filepath.Join(moved, filepath.Base(target))} {
				if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
					t.Error("目录移位后仍发布了文件")
				}
			}
			assertText(t, before, originalText)
			if snap, err := s.data.ReadSnapshot("writes", w.Operation); err != nil || snap.Revision != 2 {
				t.Fatal("外改后生成了成功回执")
			}
		})
	}
}
