package library

import (
	"encoding/json/v2"
	"errors"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

func TestStaleUnchangedScan(t *testing.T) {
	dir := t.TempDir()
	putNote(t, dir, "A.md", "---\nzn_id: N4\n---\n原件")
	l, id := openNotes(t, t.TempDir(), dir)
	g := allowNotes(t, l, id, "1")
	if _, err := l.Scan(t.Context(), g, "", nil); err != nil {
		t.Fatal(err)
	}
	seedAssistant(t, l, id)
	// 慢扫描完成读取、尚未交付，快扫描已经提交了同一文件的外改。
	_, rev, err := l.loadBook(id)
	if err != nil {
		t.Fatal(err)
	}
	putNote(t, dir, "A.md", "---\nzn_id: N4\n---\n新批注")
	report, err := l.Scan(t.Context(), g, "", nil)
	if err != nil || report.Notes[0].Protection != "edited" {
		t.Fatal(err)
	}
	if err := l.commitBook(id, rev, nil); !errors.Is(err, ErrChanged) {
		t.Fatal("旧扫描可以交付已失效的保护状态", err)
	}
}

func TestRoomForMissing(t *testing.T) {
	b := book{Schema: 1, Files: []binding{priorNote(), {Protection: "unknown"}, {Protection: "missing", Missing: true}}}
	before, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	after, err := json.Marshal(book{Schema: 1, Files: reconcile(b.Files, nil, local.MarkdownSet{})})
	if err != nil {
		t.Fatal(err)
	}
	margin := len(after) - len(before)
	if margin <= 0 || b.fits(local.SnapshotLimit-margin+1) || !b.fits(local.SnapshotLimit-margin) {
		t.Fatal("保护表没有按所有原件失联的情形预留空间")
	}
}
