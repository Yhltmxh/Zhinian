package local

import (
	"context"
	"errors"
	"os"
	"slices"
	"strconv"
	"testing"
)

func TestMarkdownKeepsAllIdentities(t *testing.T) {
	dir := t.TempDir()
	s, w := openForWrite(t, dir)
	if err := s.StageNew(w, originalText); err != nil {
		t.Fatal(err)
	}
	base, err := s.PublishNew(w, originalText, "G1")
	if err != nil {
		t.Fatal(err)
	}
	addFile(t, dir, "sources/图片.bin", []byte{0, 1})
	addFile(t, dir, "sources/编码.md", []byte{0xff})
	addFile(t, dir, "sources/零字节.md", []byte{0})
	addFile(t, dir, "sources/.obsidian/忽略.md", originalText)
	set, err := s.Markdown(t.Context())
	if err != nil || len(set.Files) != 1 || set.Files[0].Base != base || set.Files[0].Path != w.Path || set.Files[0].Text != string(originalText) ||
		!slices.Equal(set.Unavailable, []string{"编码.md", "零字节.md"}) ||
		!slices.Equal(set.Attachments, []string{"图片.bin"}) || set.Skipped != 3 || len(set.Unread) != 3 {
		t.Fatal("身份或跳过计数不完整", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if set, err := s.Markdown(ctx); !errors.Is(err, context.Canceled) || len(set.Files) > 0 {
		t.Fatal("取消后仍取得内容", err)
	}
}

func TestMarkdownCombinedLimit(t *testing.T) {
	dir := t.TempDir()
	for i := range 17 {
		p := addFile(t, dir, strconv.Itoa(i)+".md", nil)
		if err := os.Truncate(p, SnapshotLimit); err != nil {
			t.Fatal(err)
		}
	}
	if set, err := scanVault(t, dir).Markdown(t.Context()); !errors.Is(err, ErrScanLimit) || len(set.Files) != 0 {
		t.Fatal("整库超限后仍返回截断清单", err)
	}
}
