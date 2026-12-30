package archive

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// 文件回执已落盘但映射尚未补齐。回执目录整份丢失也不能让改名或删除的阅读版重新出现。
func TestUnmappedPublicationMissingWrite(t *testing.T) {
	for _, mode := range []string{"首份改名", "首份删除", "增量改名", "增量删除"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			ctx := t.Context()
			var op evidence
			var original SaveRequest
			t.Run("发布后中断", func(t *testing.T) {
				a := openArchive(t, root)
				in := chatInput()
				if mode == "增量改名" || mode == "增量删除" {
					saveVersion(t, a, in, "1")
					in = extend(in, "改名后不应再生成的原话")
				}
				original = request(t, a, in, "2")
				op = beforeMapping(t, a, original)
			})
			path := filepath.Join(root, "sources", op.Write.Path)
			before, err := publishedInfo(path)
			if err != nil {
				t.Fatal(err)
			}
			removed := mode == "首份删除" || mode == "增量删除"
			if removed {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Rename(path, path+".moved.md"); err != nil {
				t.Fatal(err)
			}
			receipt := filepath.Join(root, "private", "writes", op.Write.Operation)
			away := filepath.Join(root, "移开的回执")
			if err := os.Rename(receipt, away); err != nil {
				t.Fatal(err)
			}
			a := openArchive(t, root)
			if a.data.UnusedWrite(op.Write.Operation) {
				t.Error("把已交接的操作号判作未用")
			}
			if ok, err := a.Confirmed(ctx, original); ok || !errors.Is(err, ErrUnverified) {
				t.Error("缺回执时未要求核对", err)
			}
			for _, r := range []SaveRequest{original, request(t, a, original.Input, "3")} {
				if _, err := a.Save(ctx, r); !errors.Is(err, ErrUnverified) {
					t.Error("续办或重导未拒绝", err)
				}
			}
			for _, name := range []string{receipt, path} {
				if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("缺回执时重建了写入记录或阅读版")
				}
			}
			if err := os.Rename(away, receipt); err != nil {
				t.Fatal(err)
			}
			if ok, err := a.Confirmed(ctx, original); !ok || err != nil {
				t.Fatal("回执恢复后未能补映射", err)
			}
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("补映射重放正文")
			}
			if !removed {
				moved, err := os.Stat(path + ".moved.md")
				if err != nil || !os.SameFile(moved, before) {
					t.Fatal("已改名的阅读版发生变化")
				}
			}
		})
	}
}

func TestLostDeltaWriteAndMappingStopNewPlan(t *testing.T) {
	root := t.TempDir()
	a := openArchive(t, root)
	first := chatInput()
	saveVersion(t, a, first, "1")
	next := extend(first, "只存一次")
	ref, _ := saveVersion(t, a, next, "2")
	for _, area := range []string{"archive", "writes"} {
		if err := os.Rename(filepath.Join(root, "private", area, ref.slot(true)), filepath.Join(root, "移走-"+area)); err != nil {
			t.Fatal(err)
		}
	}
	next.Title += "改名"
	third := mustRef(t, next)
	if _, err := a.Save(t.Context(), request(t, a, next, "3")); !errors.Is(err, ErrUnverified) {
		t.Fatal("同一会话缺少增量历史仍登记了新计划", err)
	}
	if _, err := a.data.ReadSnapshot("archive", third.slot(true)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("缺少增量历史仍写入了证据")
	}
}
