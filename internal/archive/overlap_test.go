package archive

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// 发布和补映射之间到来的另一批只能沿用实际成功的回执，不能把同段原话再新建一份。
func TestOverlapPublishedBeforeMapping(t *testing.T) {
	dir := t.TempDir()
	a := openArchive(t, dir)
	in := chatInput()
	saveVersion(t, a, in, "1")
	more := extend(in, "新增部分只存一次")
	pending := request(t, a, more, "2")
	second := beforeMapping(t, a, pending)
	rescind(t, a, pending.Grant, "3")
	adjusted := more
	adjusted.Title += "改名"
	third, _ := saveVersion(t, a, adjusted, "4")
	if ok, err := a.Confirmed(t.Context(), pending); !ok || err != nil {
		t.Fatal("丢失文件已确认的旧决定", err)
	}
	checkReusedText(t, dir, second.Ref, third)
}

func checkReusedText(t *testing.T, dir string, saved, reused Ref) {
	t.Helper()
	for _, ref := range []Ref{saved, reused} {
		b, err := os.ReadFile(filepath.Join(dir, "sources", ref.write("", true).Path))
		if err != nil || bytes.Contains(b, []byte("新增部分只存一次")) != (ref == saved) {
			t.Fatal("重复发布或丢失同一段原话", err)
		}
	}
}

func TestOverlapWhileFirstAdditionBlocked(t *testing.T) {
	dir := t.TempDir()
	a := openArchive(t, dir)
	ctx := t.Context()
	base := chatInput()
	saveVersion(t, a, base, "1")
	more := extend(base, "新增部分只存一次")
	second := mustRef(t, more)
	file := filepath.Join(dir, "sources", second.write("", true).Path)
	if err := os.WriteFile(file, []byte("人工文件"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Save(ctx, request(t, a, more, "2")); !errors.Is(err, ErrConflict) {
		t.Fatal("未遇到同名冲突")
	}
	adjusted := more
	adjusted.Title += "改名"
	third := mustRef(t, adjusted)
	if _, err := a.Save(ctx, request(t, a, adjusted, "3")); !errors.Is(err, ErrConflict) {
		t.Fatal("同一段新原话的归属未决，却在另一份增量中落盘", err)
	}
	if _, err := a.data.ReadSnapshot("archive", third.slot(true)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("在冲突未解时固定了重叠的保存计划")
	}
	// 不含争议原话的独立修订仍可完成。
	saveVersion(t, a, extend(base, "另一条不同文字"), "4")
	if err := os.Rename(file, filepath.Join(dir, "移走的人工文件")); err != nil {
		t.Fatal(err)
	}
	saveVersion(t, a, more, "5")
	saveVersion(t, a, adjusted, "6")
	checkReusedText(t, dir, second, third)
}

func TestLostEarlierMappingBlocksBrokenPlans(t *testing.T) {
	for _, mode := range []string{"direct", "via-later", "lost-write-and-evidence"} {
		dir := t.TempDir()
		a := openArchive(t, dir)
		base := chatInput()
		saveVersion(t, a, base, "1")
		next := extend(base, "新增部分只存一次")
		second, _ := saveVersion(t, a, next, "2")
		if mode != "direct" {
			next.Title += "中间版本"
			saveVersion(t, a, next, "3")
		}
		if err := os.Rename(filepath.Join(dir, "private", "archive", second.slot(true)), filepath.Join(dir, "移走证据")); err != nil {
			t.Fatal(err)
		}
		if mode == "lost-write-and-evidence" {
			operation := second.write("", true).Operation
			if err := os.Rename(filepath.Join(dir, "private", "writes", operation), filepath.Join(dir, "移走回执")); err != nil {
				t.Fatal(err)
			}
		}
		next.Title += "改名"
		next.Messages = append(next.Messages, Message{Key: "last", Position: 4, Parent: "new", Text: "继续", Role: "user"})
		ref := mustRef(t, next)
		if _, err := a.Save(t.Context(), request(t, a, next, "4")); !errors.Is(err, ErrUnverified) {
			t.Error("缺少证据的版本被当成从未发布", err)
		}
		if _, err := a.data.ReadSnapshot("archive", ref.slot(true)); !errors.Is(err, os.ErrNotExist) || !a.data.UnusedWrite(ref.write("", true).Operation) {
			t.Error("在缺失出处时登记了断裂的证据或写入记录")
		}
	}
}

func TestUnrelatedFolderIsIsolated(t *testing.T) {
	dir := t.TempDir()
	a := openArchive(t, dir)
	initial := chatInput()
	first, _ := saveVersion(t, a, initial, "1")
	for _, area := range []string{"archive", "writes"} {
		if err := os.Mkdir(filepath.Join(dir, "private", area, "损坏的无关目录"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	saveVersion(t, a, extend(initial, "增量"), "2")
	if err := os.Mkdir(filepath.Join(dir, "private", "archive", first.prefix()+"不明记录"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Save(t.Context(), request(t, a, extend(initial, "再次编辑"), "3")); !errors.Is(err, ErrUnverified) {
		t.Fatal("忽略了属于本会话的异常记录")
	}
}
