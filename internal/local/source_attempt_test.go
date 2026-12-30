package local

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestNewSourceAttemptMustMatchStage(t *testing.T) {
	root := t.TempDir()
	s, w := openForWrite(t, root)
	if err := s.StageNew(w, originalText); err != nil {
		t.Fatal(err)
	}
	c, err := s.creation(w, originalText)
	if err != nil {
		t.Fatal(err)
	}
	other := c
	other.File = digest([]byte("同内容的另一个文件"))
	m, err := other.attempt()
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.data.SaveSnapshot("sourceattempts", w.Operation, 0, b); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishNew(w, originalText, "G1"); !errors.Is(err, ErrDamaged) {
		t.Fatal("沿用另一份暂存的标记", err)
	}
	assertText(t, filepath.Join(root, "private", "staging", c.Temp), originalText)
}

// 旧版本只有写入回执。查阅和按原键核对都不补写标记。
func TestNewSourceAttemptLegacyReceipt(t *testing.T) {
	root := t.TempDir()
	s, w := openForWrite(t, root)
	if err := s.StageNew(w, originalText); err != nil {
		t.Fatal(err)
	}
	want, err := s.PublishNew(w, originalText, "G1")
	if err != nil {
		t.Fatal(err)
	}
	mark := filepath.Join(root, "private", "sourceattempts", w.Operation)
	if err := os.Rename(mark, filepath.Join(root, "移走标记")); err != nil {
		t.Fatal(err)
	}
	if got, grant, err := s.data.Publication(w, originalText); err != nil || got != want || grant != "G1" {
		t.Fatal("未保留旧版回执", err)
	}
	if got, err := s.PublishNew(w, originalText, "G1"); err != nil || got != want {
		t.Fatal("旧版回执重交未返回原文件", err)
	}
	if _, err := os.Lstat(mark); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("查回旧回执时补造了发布尝试")
	}
}

// 独立标记不能代替回执，也不能由后一次尝试覆盖不认识的版本。
func TestNewSourceUnknownAttempt(t *testing.T) {
	root := t.TempDir()
	s, w := openForWrite(t, root)
	if err := s.StageNew(w, originalText); err != nil {
		t.Fatal(err)
	}
	body := []byte("{\"schema\":99}")
	if _, err := s.data.SaveSnapshot("sourceattempts", w.Operation, 0, body); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishNew(w, originalText, "G1"); err == nil {
		t.Fatal("未核对发布标记")
	}
	if _, err := os.Stat(filepath.Join(root, "sources", w.Path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("标记损坏时创建了新文件")
	}
	if got, err := s.data.ReadSnapshot("sourceattempts", w.Operation); err != nil || got.Revision != 1 || string(got.Body) != string(body) {
		t.Fatal("覆盖了原标记")
	}
	if v, err := s.data.ReadSnapshot("writes", w.Operation); err != nil || v.Revision != 2 {
		t.Fatal("暂存记录被改写")
	}
}
