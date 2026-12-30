package local

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// NTFS 上只拿到 os.Root 仍能移动目录。发布期间两级目录都必须拒绝改名，关闭后释放。
func TestNewSourceHoldFoldersUntilConfirmed(t *testing.T) {
	for _, part := range []string{"example", "example/C1"} {
		t.Run(part, func(t *testing.T) {
			root := t.TempDir()
			s, w := openForWrite(t, root)
			if err := s.StageNew(w, originalText); err != nil {
				t.Fatal(err)
			}
			dir, _, err := s.folder(w, false)
			if err != nil {
				t.Fatal(err)
			}
			from := filepath.Join(root, "sources", part)
			moved := filepath.Join(root, "尝试移走")
			moveErr := os.Rename(from, moved)
			if err := dir.Close(); err != nil {
				t.Fatal(err)
			}
			if moveErr == nil {
				t.Fatal("提交期间仍能移走原目录")
			}
			if err := os.Rename(from, moved); err != nil {
				t.Fatal("关闭后未释放目录", err)
			}
			if _, err := s.PublishNew(w, originalText, "G1"); !errors.Is(err, ErrSourceConflict) {
				t.Fatal("移动后仍允许发布", err)
			}
			if err := os.Rename(moved, from); err != nil {
				t.Fatal(err)
			}
			if _, err := s.PublishNew(w, originalText, "G1"); err != nil {
				t.Fatal("原目录恢复后未能发布", err)
			}
			if err := os.Rename(from, moved); err != nil {
				t.Fatal("发布完成后未释放目录", err)
			}
		})
	}
}
