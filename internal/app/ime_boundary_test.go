package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// 个人版、回退版和从旧版重建都必须受同一组历史目标约束。
func TestIMEExportHistoryAcrossRoots(t *testing.T) {
	for _, cause := range []string{"denied", "changed", "pending"} {
		t.Run(cause, func(t *testing.T) {
			t.Setenv("LOCALAPPDATA", t.TempDir())
			data, outer := t.TempDir(), t.TempDir()
			root := filepath.Join(outer, "original")
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			a := openExportApp(t, data, root)
			first, second := saveIMESamples(t, a)
			_, c := exportOffer(t, a, exportQuery(t, a, second, "first", ""))
			old := finishExport(t, a, c)
			ctx := t.Context()
			switch cause {
			case "denied":
				revokeIME(t, a, second.Read)
			case "changed":
				if err := os.WriteFile(filepath.Join(root, old.ID, "zhinian_phrase.txt"), []byte("保留人工"), 0600); err != nil {
					t.Fatal(err)
				}
			case "pending":
				_, c := exportOffer(t, a, exportQuery(t, a, first, "checked", old.ID))
				queued := queueExport(t, a, c)
				w, err := a.startIMEExport(ctx, queued.ID)
				if err != nil {
					t.Fatal(err)
				}
				if err = w.stage(); err != nil {
					t.Fatal(err)
				}
				w.done()
			}
			a.Stop()
			closeApp(t, a)
			a = openExportApp(t, data, root)
			blocked := map[string]string{"denied": "denied", "pending": "review", "changed": "changed"}[cause]
			if p := exportPanel(t, a); p.Blocked != blocked || p.Latest != old.ID {
				t.Fatal("未保留目标状态", p.Blocked)
			}
			current := first
			if cause != "denied" {
				current = second
			}
			rebuildIME(t, a, 2, first, openVersion(t, a, first).Rows)
			third := allowVersion(t, a, 3)
			saveRows(t, a, third, openVersion(t, a, third).Rows)
			fourth := allowVersion(t, a, 4)
			deny := func(a *App) {
				t.Helper()
				for _, ref := range []IMERef{first, current, third, fourth} {
					q := exportQuery(t, a, ref, "unknown", "")
					if v, err := a.PreviewIMEExport(ctx, q); err == nil || v.Ticket != "" || v.Dictionary != "" {
						t.Fatal("越过历史目标", ref.Version)
					}
				}
			}
			deny(a)
			a.Stop()
			closeApp(t, a)
			moved := filepath.Join(outer, "moved")
			if err := os.Rename(root, moved); err != nil {
				t.Fatal(err)
			}
			child := filepath.Join(moved, "empty")
			for _, path := range []string{root, child} {
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			for _, path := range []string{child, moved, root, outer} {
				a = openExportApp(t, data, path)
				deny(a)
				a.Stop()
				closeApp(t, a)
			}
			expectEmptyIME(t, child)
			expectEmptyIME(t, root)
			if cause == "changed" {
				if b, err := os.ReadFile(filepath.Join(moved, old.ID, "zhinian_phrase.txt")); err != nil || string(b) != "保留人工" {
					t.Fatal("人工改动丢失")
				}
			} else {
				checkIMEFiles(t, filepath.Join(moved, old.ID), 2)
			}
			fresh := t.TempDir()
			b := reopenIME(t, data, fresh)
			b.recoverIME(ctx)
			if p := exportPanel(t, b); p.Latest != "" || p.Blocked != "" || p.Needed != 0 {
				t.Fatal("独立空目录受旧目标阻塞", p.Blocked)
			}
			if v, err := b.PreviewIMEExport(ctx, exportQuery(t, b, third, "checked", old.ID)); err == nil || v.Changes != nil {
				t.Fatal("借用其他目标回执")
			}
			_, newCmd := exportOffer(t, b, exportQuery(t, b, third, "unknown", ""))
			j := finishExport(t, b, newCmd)
			if j.Target == old.Target || j.Version != 3 {
				t.Fatal("新目标签收号或版本错误")
			}
			if names, err := os.ReadDir(fresh); err != nil || len(names) != 1 {
				t.Fatal("重建发布不唯一")
			}
			_, newCmd = exportOffer(t, b, exportQuery(t, b, fourth, "checked", j.ID))
			finishExport(t, b, newCmd)
		})
	}
}

func TestIMEExportRebuildNeedsFreshRoot(t *testing.T) {
	a, _, root := exportFixture(t)
	first, _ := saveIMESamples(t, a)
	_, cmd := exportOffer(t, a, exportQuery(t, a, first, "first", ""))
	before := finishExport(t, a, cmd)
	rebuildIME(t, a, 2, first, openVersion(t, a, first).Rows)
	third := allowVersion(t, a, 3)
	saveRows(t, a, third, openVersion(t, a, third).Rows)
	fourth := allowVersion(t, a, 4)
	for _, ref := range []IMERef{third, fourth} {
		if _, err := a.PreviewIMEExport(t.Context(), exportQuery(t, a, ref, "unknown", "")); !errors.Is(err, ErrIMEFresh) {
			t.Fatal("追加修订绕过独立空目录", err)
		}
	}
	checkIMEFiles(t, filepath.Join(root, before.ID), 1)
}

func TestIMEExportOriginalGrants(t *testing.T) {
	for _, source := range []string{"baseline", "last", "output"} {
		t.Run(source, func(t *testing.T) {
			a, _, root := exportFixture(t)
			one, two, three := imeSkipped(t, a)
			_, cmd := exportOffer(t, a, exportQuery(t, a, one, "first", ""))
			base := finishExport(t, a, cmd)
			_, cmd = exportOffer(t, a, exportQuery(t, a, two, "unknown", ""))
			finishExport(t, a, cmd)
			ctx := t.Context()
			ref := map[string]IMERef{"baseline": one, "last": two, "output": three}[source]
			preview, cmd := exportOffer(t, a, exportQuery(t, a, three, "checked", base.ID))
			revokeIME(t, a, ref.Read)
			if err := a.ConfirmDelivery(ctx, preview); err == nil {
				t.Fatal("撤权后仍可交付")
			}
			if _, err := a.SubmitIMEExport(ctx, cmd); err == nil {
				t.Fatal("撤权后仍签收")
			}
			if v, err := a.PreviewIMEExport(ctx, exportQuery(t, a, three, "checked", base.ID)); !errors.Is(err, ErrDenied) || v.Changes != nil || v.Table != "" {
				t.Fatal("撤权后以旧版空表计算差异", err)
			}
			changed := cmd
			changed.IMEExportQuery = exportQuery(t, a, three, "unknown", "")
			if _, err := a.SubmitIMEExport(ctx, changed); err == nil {
				t.Fatal("切换未知复用旧确认")
			}
			renewed := allowVersion(t, a, ref.Version)
			if renewed == ref {
				t.Fatal("重授未改变许可号")
			}
			if source == "output" {
				three = renewed
			}
			changed.IMEExportQuery = exportQuery(t, a, three, "checked", base.ID)
			if _, err := a.SubmitIMEExport(ctx, changed); err == nil {
				t.Fatal("重授未使原确认作废")
			}
			_, newCmd := exportOffer(t, a, changed.IMEExportQuery)
			j := queueExport(t, a, newCmd)
			revokeIME(t, a, renewed.Read)
			allowVersion(t, a, renewed.Version)
			if err := a.runIMEExport(ctx); err != nil {
				t.Fatal(err)
			}
			if p := exportPanel(t, a); p.Jobs[0].ID != j.ID || p.Jobs[0].State != "expired" {
				t.Fatal("签收后借用新读权发布", p.Jobs[0].State)
			}
			if names, err := os.ReadDir(root); err != nil || len(names) != 2 {
				t.Fatal("撤权后目标有新增")
			}
		})
	}
}

func TestIMEExportReplacedAfterQueue(t *testing.T) {
	a, _, root := exportFixture(t)
	one, _ := saveIMESamples(t, a)
	_, cmd := exportOffer(t, a, exportQuery(t, a, one, "first", ""))
	j := queueExport(t, a, cmd)
	if err := os.Mkdir(filepath.Join(root, j.ID), 0700); err != nil {
		t.Fatal(err)
	}
	if err := a.runIMEExport(t.Context()); err != nil {
		t.Fatal(err)
	}
	expectEmptyIME(t, filepath.Join(root, j.ID))
	if p := exportPanel(t, a); p.Blocked != "review" || p.Jobs[0].State != "review" || p.Latest != "" {
		t.Fatal("签收后抢建未暂停", p.Blocked, p.Jobs[0].State)
	}
}

func TestIMEExportLostTaskGrant(t *testing.T) {
	a, data, _ := exportFixture(t)
	one, _ := saveIMESamples(t, a)
	_, cmd := exportOffer(t, a, exportQuery(t, a, one, "first", ""))
	j := queueExport(t, a, cmd)
	if err := os.Rename(filepath.Join(data, "private", imeTasks, j.ID), filepath.Join(t.TempDir(), "lost")); err != nil {
		t.Fatal(err)
	}
	if err := a.runIMEExport(t.Context()); !errors.Is(err, ErrIsolated) {
		t.Fatal("损坏任务未被隔离", err)
	}
	p := exportPanel(t, a)
	if p.Blocked != "review" || p.Jobs[0].Reason != "record" {
		t.Fatal("未保留原目标限制")
	}
	status, err := a.Permissions()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range status.Grants {
		if g.ID == j.Grant {
			t.Fatal("无法开工时未交还本次许可")
		}
	}
}

func TestIMEExportHeldAcrossQueries(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data, root := t.TempDir(), t.TempDir()
	a := openExportApp(t, data, root)
	one, _ := saveIMESamples(t, a)
	_, cmd := exportOffer(t, a, exportQuery(t, a, one, "first", ""))
	j := queueExport(t, a, cmd)
	ctx := t.Context()
	if err := a.runIMEExport(ctx); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, j.ID, "zhinian_phrase.txt")
	original, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, []byte("修改过"), 0600); err != nil {
		t.Fatal(err)
	}
	p := exportPanel(t, a)
	if p.Jobs[0].State != "review" || p.Jobs[0].Reason != "changed" {
		t.Fatal("未识别成品外改")
	}
	if v, err := a.SubmitIMEExport(ctx, cmd); err != nil || v != p.Jobs[0] {
		t.Error("原键查询未反映变化", err)
	}
	if v, err := a.CancelIMEExport(ctx, IMEExportCancel{ID: j.ID, Grant: j.Grant}); err != nil || v != p.Jobs[0] {
		t.Error("取消回执未反映变化", err)
	}
	a.Stop()
	closeApp(t, a)
	if err = os.WriteFile(file, original, 0600); err != nil {
		t.Fatal(err)
	}
	b := reopenIME(t, data, root)
	if p := exportPanel(t, b); p.Blocked == "" || p.Jobs[0].State != "review" {
		t.Fatal("自动恢复字节解除了已知外改限制")
	}
}

func TestIMEExportMissingReceiptStopsApproval(t *testing.T) {
	for _, way := range []string{"list", "command", "separate"} {
		t.Run(way, func(t *testing.T) {
			t.Setenv("LOCALAPPDATA", t.TempDir())
			data, root := t.TempDir(), t.TempDir()
			a := openExportApp(t, data, root)
			one, two := saveIMESamples(t, a)
			_, cmd := exportOffer(t, a, exportQuery(t, a, one, "first", ""))
			j := finishExport(t, a, cmd)
			_, next := exportOffer(t, a, exportQuery(t, a, two, "unknown", ""))
			dir := filepath.Join(data, "private", imeProofs, j.ID)
			missing := filepath.Join(t.TempDir(), "missing")
			if err := os.Rename(dir, missing); err != nil {
				t.Fatal(err)
			}
			if way == "separate" {
				a.Stop()
				closeApp(t, a)
				b := reopenIME(t, data, t.TempDir())
				_, c := exportOffer(t, b, exportQuery(t, b, two, "unknown", ""))
				finishExport(t, b, c)
				return
			}
			defer closeApp(t, a)
			defer a.Stop()
			if way == "list" {
				if p := exportPanel(t, a); p.Blocked != "review" || p.Jobs[0].Reason != "record" {
					t.Fatal("缺少回执仍可使用目标")
				}
			} else if _, err := a.SubmitIMEExport(t.Context(), next); err == nil {
				t.Fatal("缺回执仍签收")
			}
			if err := os.Rename(missing, dir); err != nil {
				t.Fatal(err)
			}
			if _, err := a.SubmitIMEExport(t.Context(), next); err == nil {
				t.Fatal("回执移回可套用旧确认")
			}
			_, c := exportOffer(t, a, exportQuery(t, a, two, "unknown", ""))
			finishExport(t, a, c)
		})
	}
}

func TestIMEExportCancelBeforeFirstWrite(t *testing.T) {
	a, _, root := exportFixture(t)
	one, _ := saveIMESamples(t, a)
	_, cmd := exportOffer(t, a, exportQuery(t, a, one, "first", ""))
	j := queueExport(t, a, cmd)
	ctx := t.Context()
	w, err := a.startIMEExport(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer w.done()
	if current, err := a.CancelIMEExport(ctx, IMEExportCancel{ID: j.ID, Grant: j.Grant}); err != nil || !current.Stopping {
		t.Fatal("没有受理取消", err)
	}
	err = w.stage()
	if err == nil || w.ctx.Err() == nil {
		t.Fatal("已受理取消后仍开始写入")
	}
	expectEmptyIME(t, root)
	if err = a.settleIME(ctx, j.ID, err); err != nil {
		t.Fatal(err)
	}
	if p := exportPanel(t, a); p.Jobs[0].State != "cancelled" || p.Blocked != "" {
		t.Fatal("未完成取消", p.Blocked, p.Jobs[0].State)
	}
}
