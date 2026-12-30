package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOnlyPublishedBaselines(t *testing.T) {
	dir := t.TempDir()
	s, w := openForWrite(t, dir)
	for i := 0; i < 2; i++ {
		entries, err := s.Publications(t.Context())
		if err != nil || len(entries) != 0 {
			t.Fatal("空库或仅有暂存时出现已发布文件", err)
		}
		if err := s.StageNew(w, originalText); err != nil {
			t.Fatal(err)
		}
	}
	base, err := s.PublishNew(w, originalText, "G1")
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "sources", w.Path)
	if err := os.Rename(p, filepath.Join(dir, "sources", "已改名.md")); err != nil {
		t.Fatal(err)
	}
	entries, err := s.Publications(t.Context())
	if err != nil || len(entries) != 1 || entries[0].Create != w || entries[0].File != base {
		t.Fatal("发布基线受移动影响", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if items, err := s.Publications(ctx); !errors.Is(err, context.Canceled) || len(items) > 0 {
		t.Fatal("中止时交付了发布清单", err)
	}
	if _, err := s.data.SaveSnapshot("writes", "O2", 0, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if items, err := s.Publications(t.Context()); err == nil || len(items) > 0 {
		t.Fatal("回执损坏后仍交付部分清单")
	}
}
