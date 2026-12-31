package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// 在同一组合成目录上重开进程状态。close 后不会持有旧目标或许可。
func reopenIME(t *testing.T, data, target string) *App {
	t.Helper()
	a := openExportApp(t, data, target)
	t.Cleanup(func() { a.Stop(); closeApp(t, a) })
	return a
}

// 逐步推进到发布意图、真实改名或成品被移回的时点，再重开数据根。
// 后两种现场中只有完整成品可以补回执。原名暂存也可能是发布后被移回的。
func TestIMEExportPassiveRecovery(t *testing.T) {
	for _, state := range []string{"queued", "writing", "staged", "publishing", "moved", "returned", "missing", "swapped", "other"} {
		t.Run(state, func(t *testing.T) {
			t.Setenv("LOCALAPPDATA", t.TempDir())
			data, root := t.TempDir(), t.TempDir()
			a := openExportApp(t, data, root)
			one, _ := saveIMESamples(t, a)
			ctx := t.Context()
			_, c := exportOffer(t, a, exportQuery(t, a, one, "unknown", ""))
			j := queueExport(t, a, c)
			if state != "queued" {
				w, err := a.startIMEExport(ctx, j.ID)
				if err != nil {
					t.Fatal(err)
				}
				if state != "writing" {
					if err = w.stage(); err != nil {
						t.Fatal(err)
					}
					if state == "publishing" || state == "moved" || state == "returned" {
						i, err := w.intent()
						if err != nil {
							t.Fatal(err)
						}
						if state == "moved" || state == "returned" {
							err = i.move(ctx)
						}
						i.release()
						if err != nil {
							t.Fatal(err)
						}
					}
				}
				w.done()
			}
			a.Stop()
			closeApp(t, a)
			part := filepath.Join(root, "."+j.ID+".part")
			if state == "returned" {
				if err := os.Rename(filepath.Join(root, j.ID), part); err != nil {
					t.Fatal(err)
				}
			}
			if state == "missing" || state == "swapped" {
				if err := os.Rename(part, filepath.Join(t.TempDir(), "held-"+j.ID)); err != nil {
					t.Fatal(err)
				}
				if state == "swapped" {
					if err := os.Mkdir(part, 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(part, "人工"), []byte("保留"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			if state == "other" {
				elsewhere := t.TempDir()
				b := openExportApp(t, data, elsewhere)
				b.recoverIME(ctx)
				p := exportPanel(t, b)
				if p.Blocked != "" || p.Jobs[0].State != "review" {
					t.Fatal("误动未选择的目标或阻断独立目标")
				}
				checkIMEFiles(t, part, 1)
				b.Stop()
				closeApp(t, b)
			}
			b := reopenIME(t, data, root)
			if p := exportPanel(t, b); p.Jobs[0].State != "review" || p.Blocked != "review" {
				t.Fatal("重启后把未核对签收当作仍在执行")
			}
			b.recoverIME(ctx)
			b.recoverIME(ctx)
			p := exportPanel(t, b)
			old, err := b.SubmitIMEExport(ctx, c)
			if err != nil || len(p.Jobs) != 1 || p.Jobs[0] != old || old.Grant != "" {
				t.Fatal("重交没有返回唯一原任务", err)
			}
			switch state {
			case "moved":
				if p.Latest != j.ID || old.State != "exported" || p.Blocked != "" {
					t.Fatal("未凭发布意图和完整原件补回执", old.State)
				}
				checkIMEFiles(t, filepath.Join(root, j.ID), 1)
			case "publishing", "returned":
				if old.State != "review" || p.Blocked != "review" || p.Latest != "" {
					t.Fatal("发布意图后不能从暂存名推断从未发布", old.State)
				}
				checkIMEFiles(t, part, 1)
			case "missing", "swapped":
				if old.State != "review" || p.Blocked != "review" || p.Latest != "" {
					t.Fatal("暂存遗失或被替换却报告确定结果")
				}
				if state == "swapped" {
					if data, err := os.ReadFile(filepath.Join(part, "人工")); err != nil || string(data) != "保留" {
						t.Fatal("改动了替换件", err)
					}
				}
			default:
				if old.State != "expired" || old.Reason != "interrupted" || p.Latest != "" || p.Blocked != "" {
					t.Fatal("未执行的旧确认未过期", old.State)
				}
				expectEmptyIME(t, root)
			}
		})
	}
}

func TestIMEExportOldReceiptHeld(t *testing.T) {
	for _, at := range []string{"preview", "writing", "staged"} {
		t.Run(at, func(t *testing.T) {
			t.Setenv("LOCALAPPDATA", t.TempDir())
			data, root := t.TempDir(), t.TempDir()
			a := openExportApp(t, data, root)
			one, two, three := imeSkipped(t, a)
			_, c := exportOffer(t, a, exportQuery(t, a, one, "first", ""))
			j := finishExport(t, a, c)
			_, c = exportOffer(t, a, exportQuery(t, a, two, "unknown", ""))
			j2 := finishExport(t, a, c)
			q := exportQuery(t, a, three, "checked", j.ID)
			_, c = exportOffer(t, a, q)
			ctx := t.Context()
			var w *imeWork
			if at != "preview" {
				queued := queueExport(t, a, c)
				var err error
				w, err = a.startIMEExport(ctx, queued.ID)
				if err != nil {
					t.Fatal(err)
				}
				if at == "staged" {
					if err = w.stage(); err != nil {
						t.Fatal(err)
					}
				}
			}
			file := filepath.Join(root, j.ID, "zhinian_phrase.txt")
			if err := os.WriteFile(file, []byte("人工"), 0600); err != nil {
				t.Fatal(err)
			}
			if w == nil {
				if _, err := a.PreviewIMEExport(ctx, q); !errors.Is(err, ErrIMETarget) {
					t.Fatal("外改基准仍可选", err)
				}
			} else {
				var cause error
				if at == "staged" {
					cause = w.publish()
				} else {
					cause = w.stage()
				}
				if cause == nil {
					t.Fatal("基准外改后仍发布")
				}
				if err := a.settleIME(ctx, c.id(), cause); err != nil {
					t.Fatal(err)
				}
				w.done()
				if _, err := os.Stat(filepath.Join(root, "."+c.id()+".part")); at == "staged" && err != nil {
					t.Fatal("外改后未保留双方", err)
				}
			}
			a.Stop()
			closeApp(t, a)
			b := reopenIME(t, data, root)
			b.recoverIME(ctx)
			p := exportPanel(t, b)
			if p.Blocked != "review" || p.Latest != j2.ID {
				t.Fatal("已发现旧基准外改，重启却解除暂停", p.Blocked)
			}
			if _, err := b.PreviewIMEExport(ctx, exportQuery(t, b, three, "unknown", "")); err == nil {
				t.Fatal("换成未知仍使用暂停目标")
			}
			if raw, err := os.ReadFile(file); err != nil || string(raw) != "人工" {
				t.Fatal("改动人工内容")
			}
		})
	}
}
