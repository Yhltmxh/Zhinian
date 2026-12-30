package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// 模拟只还原轮换中的一个快照文件。较早两代仍相邻，单靠它们不足以证明从未发布或暂停。
func TestIMEExportRollbackTaskFiles(t *testing.T) {
	for _, step := range []string{"intent", "hold"} {
		t.Run(step, func(t *testing.T) {
			t.Setenv("LOCALAPPDATA", t.TempDir())
			data, root := t.TempDir(), t.TempDir()
			a := openExportApp(t, data, root)
			one, _ := saveIMESamples(t, a)
			_, cmd := exportOffer(t, a, exportQuery(t, a, one, "first", ""))
			j := queueExport(t, a, cmd)
			ctx := t.Context()
			w, err := a.startIMEExport(ctx, j.ID)
			if err != nil {
				t.Fatal(err)
			}
			state := filepath.Join(data, "private", imeTasks, j.ID, "0.json")
			if err = w.stage(); err != nil {
				t.Fatal(err)
			}
			writing, err := os.ReadFile(state)
			if err != nil {
				t.Fatal(err)
			}
			i, err := w.intent()
			if err != nil {
				t.Fatal(err)
			}
			err = i.move(ctx)
			if err == nil && step == "hold" {
				err = a.recordIMEPublication(i.task)
			}
			i.release()
			w.done()
			if err != nil {
				t.Fatal(err)
			}
			folder := filepath.Join(root, j.ID)
			if step == "hold" {
				writing, err = os.ReadFile(state)
				if err != nil {
					t.Fatal(err)
				}
				file := filepath.Join(folder, "zhinian_phrase.txt")
				before, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(file, []byte("外部内容"), 0600); err != nil {
					t.Fatal(err)
				}
				if p := exportPanel(t, a); p.Jobs[0].State != "review" {
					t.Fatal("外改未暂停")
				}
				if err = os.WriteFile(file, before, 0600); err != nil {
					t.Fatal(err)
				}
			}
			a.Stop()
			closeApp(t, a)
			if step == "intent" {
				part := filepath.Join(root, "."+j.ID+".part")
				if err := os.Rename(folder, part); err != nil {
					t.Fatal(err)
				}
				folder = part
			}
			if err := os.WriteFile(state, writing, 0600); err != nil {
				t.Fatal(err)
			}
			b := reopenIME(t, data, root)
			b.recoverIME(ctx)
			checkIMEFiles(t, folder, 1)
			p := exportPanel(t, b)
			if p.Blocked != "review" || p.Jobs[0].State != "review" {
				t.Fatal("还原旧代丢失发布意图或外改限制", p.Blocked)
			}
		})
	}
}

func TestIMEExportQueueCollisionAtRestart(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data, root := t.TempDir(), t.TempDir()
	a := openExportApp(t, data, root)
	one, _ := saveIMESamples(t, a)
	_, cmd := exportOffer(t, a, exportQuery(t, a, one, "first", ""))
	j := queueExport(t, a, cmd)
	a.Stop()
	closeApp(t, a)
	fake := filepath.Join(root, j.ID)
	if err := os.Mkdir(fake, 0700); err != nil {
		t.Fatal(err)
	}
	b := reopenIME(t, data, root)
	b.recoverIME(t.Context())
	expectEmptyIME(t, fake)
	if err := os.Rename(fake, filepath.Join(t.TempDir(), "moved")); err != nil {
		t.Fatal(err)
	}
	if p := exportPanel(t, b); p.Blocked != "review" || p.Jobs[0].State != "review" {
		t.Fatal("重启时未保留已发现的抢建")
	}
}

func TestIMEExportMissingVersionStopsApproval(t *testing.T) {
	for _, step := range []string{"submission", "transfer", "open"} {
		t.Run(step, func(t *testing.T) {
			a, data, root := exportFixture(t)
			one, _ := saveIMESamples(t, a)
			ctx := t.Context()
			v, c := exportOffer(t, a, exportQuery(t, a, one, "first", ""))
			b, err := a.imeBook(ctx)
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(data, "private", "ime", "version-"+b.index.Entries[0].Store)
			elsewhere := filepath.Join(t.TempDir(), "away")
			if err = os.Rename(dir, elsewhere); err != nil {
				t.Fatal(err)
			}
			switch step {
			case "submission":
				_, err = a.SubmitIMEExport(ctx, c)
			case "transfer":
				err = a.ConfirmDelivery(ctx, v)
			case "open":
				_, err = a.OpenIME(ctx, one)
			}
			if !errors.Is(err, ErrStorage) {
				t.Fatal("未发现正文缺失", err)
			}
			if err = os.Rename(elsewhere, dir); err != nil {
				t.Fatal(err)
			}
			if _, err = a.SubmitIMEExport(ctx, c); err == nil {
				t.Fatal("曾失去原件仍可套用原确认")
			}
			expectEmptyIME(t, root)
		})
	}
}

func TestIMEExportRepeatHoldAfterStorageError(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data, root := t.TempDir(), t.TempDir()
	a := openExportApp(t, data, root)
	one, _ := saveIMESamples(t, a)
	_, cmd := exportOffer(t, a, exportQuery(t, a, one, "first", ""))
	j := finishExport(t, a, cmd)
	// 模拟已发现外改，但第一次写入暂停标记未成功。下一次成功核对必须先把它保存下来。
	a.imeHold = j.ID
	if p := exportPanel(t, a); p.Jobs[0].State != "review" {
		t.Fatal("原件异常未暂停")
	}
	a.Stop()
	closeApp(t, a)
	b := reopenIME(t, data, root)
	if p := exportPanel(t, b); p.Jobs[0].State != "review" {
		t.Fatal("存储恢复后未持久记录外改")
	}
}
