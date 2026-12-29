package local

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// 只在各真实文件操作之间暂停。断点不用来改变系统返回值，也不由应用代码提供测试开关。
func pauseReplacement(t *testing.T, root, at string) {
	v, w := revisionFixture(t, root)
	d := v.dir.data
	sources, err := d.OpenSources("", true)
	if err != nil {
		t.Fatal(err)
	}
	addFile(t, sources.path, "独立原话.md", []byte("资料库不参与替换"))
	addFile(t, root, "private/另一个.pending", []byte("无关"))
	d.CommitLock().Lock()
	defer d.CommitLock().Unlock()
	if at == "previous" || at == "proposal" || at == "intent" || at == "unregistered" {
		site, err := v.noteSite(w.Path)
		if err != nil {
			t.Fatal(err)
		}
		defer site.close()
		if at == "previous" {
			if err := site.history(w.Operation, true); err != nil {
				t.Fatal(err)
			}
			if _, err := site.writeVersion("previous", []byte(draftNote), w.Before.Digest); err != nil {
				t.Fatal(err)
			}
			pauseAtBoundary(t)
		}
		r, err := site.remember(t.Context(), w, []byte(revisedNote))
		if err != nil {
			t.Fatal(err)
		}
		if at == "proposal" {
			pauseAtBoundary(t)
		}
		if err := d.saveReplacement(r, 0); err != nil {
			t.Fatal(err)
		}
		if at == "intent" {
			pauseAtBoundary(t)
		}
		if _, err := site.writeVersion("pending", []byte(revisedNote), w.Digest); err != nil {
			t.Fatal(err)
		}
		pauseAtBoundary(t)
	}
	ticket, err := v.StageReplacement(t.Context(), w, []byte(revisedNote))
	if err != nil {
		t.Fatal(err)
	}
	switch at {
	case "staged":
		pauseAtBoundary(t)
	case "stopped":
		r := ticket.record
		r.State = "abandoned"
		if err := d.saveReplacement(r, 2); err != nil {
			t.Fatal(err)
		}
		pauseAtBoundary(t)
	case "cleaned":
		if _, err := v.RecoverReplacement(t.Context(), w); !errors.Is(err, ErrNotReplaced) || errors.Is(err, ErrReplacementCleanup) {
			t.Fatal(err)
		}
		pauseAtBoundary(t)
	}
	s, err := ticket.start(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if at == "attempt" {
		pauseAtBoundary(t)
	}
	paths, pending, err := s.guardReplacement(ticket.record)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.checkHandoff(ticket.record); err != nil {
		t.Fatal(err)
	}
	if err := pending.Close(); err != nil {
		t.Fatal(err)
	}
	if err := paths.captureOld(); err != nil {
		t.Fatal(err)
	}
	if at == "captured" {
		pauseAtBoundary(t)
	}
	if err := moveNew(s.work, paths.capture, s.work, "actual"); err != nil {
		t.Fatal(err)
	}
	if at == "actual" {
		pauseAtBoundary(t)
	}
	if at == "changed" || at == "frozen" {
		addFile(t, v.dir.path, w.Path, []byte("第三种正文"))
		if at == "changed" {
			pauseAtBoundary(t)
		}
		if _, err := s.confirm(ticket.record); !errors.Is(err, ErrReplacementFrozen) {
			t.Fatal(err)
		}
	} else {
		if _, err := s.confirm(ticket.record); err != nil {
			t.Fatal(err)
		}
	}
	pauseAtBoundary(t)
}

func TestWindowsReplacementKillAndRecover(t *testing.T) {
	const key = "ZHINIAN_TEST_REPLACE"
	if root := os.Getenv(key); root != "" {
		pauseReplacement(t, root, os.Getenv("ZHINIAN_TEST_AT"))
		return
	}
	for _, at := range []string{"previous", "proposal", "intent", "unregistered", "staged", "attempt", "captured", "actual", "applied", "changed", "frozen", "stopped", "cleaned"} {
		t.Run(at, func(t *testing.T) {
			root := t.TempDir()
			killAtBoundary(t, "TestWindowsReplacementKillAndRecover", key, root, at)
			d := own(t, root)
			defer release(t, d)
			v, err := d.OpenVault("")
			if err != nil {
				t.Fatal(err)
			}
			work := filepath.Join(root, "private/history/O1")
			assertContents(t, work, "previous", draftNote)
			assertContents(t, root, "private/另一个.pending", "无关")
			assertContents(t, root, "sources/独立原话.md", "资料库不参与替换")
			if at != "previous" {
				assertContents(t, work, "proposal", revisedNote)
			}
			r, _, err := d.readReplacement("O1")
			if at == "previous" || at == "proposal" {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatal("旧版保存后不应凭空生成意图")
				}
				assertContents(t, v.dir.path, "网络/笔记.md", draftNote)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(v.dir.path, r.Write.Path)
			before, err := os.Stat(name)
			if err != nil {
				t.Fatal(err)
			}
			d.CommitLock().Lock()
			defer d.CommitLock().Unlock()
			for range 2 {
				got, err := v.RecoverReplacement(t.Context(), r.Write)
				switch at {
				case "captured", "actual", "applied":
					if err != nil || got != r.after() {
						t.Fatal("缺失已发布版本的回执", err)
					}
					assertContents(t, v.dir.path, r.Write.Path, revisedNote)
					assertContents(t, work, "actual", draftNote)
				case "unregistered", "changed", "frozen":
					if got != (Baseline{}) || !errors.Is(err, ErrReplacementFrozen) {
						t.Fatal("证据冲突仍未冻结", err)
					}
					if at == "unregistered" {
						assertContents(t, work, "pending", revisedNote)
						assertContents(t, v.dir.path, r.Write.Path, draftNote)
					} else {
						assertContents(t, v.dir.path, r.Write.Path, "第三种正文")
						assertContents(t, work, "actual", draftNote)
					}
				default:
					if got != (Baseline{}) || !errors.Is(err, ErrNotReplaced) || errors.Is(err, ErrReplacementCleanup) {
						t.Fatal("未尝试提交也没有停止", err)
					}
					assertContents(t, v.dir.path, r.Write.Path, draftNote)
					if _, err := os.Stat(filepath.Join(work, "pending")); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("已登记的暂存仍未清理")
					}
				}
			}
			after, err := os.Stat(name)
			if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
				t.Fatal("恢复重写了笔记")
			}
			assertContents(t, root, "private/另一个.pending", "无关")
			assertContents(t, root, "sources/独立原话.md", "资料库不参与替换")
		})
	}
}
