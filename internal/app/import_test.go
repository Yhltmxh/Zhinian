package app

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
)

func selectionCommand(t *testing.T, a *App, p Preview, key string, items ...int) ImportCommand {
	t.Helper()
	c := ImportCommand{Decision: decide(t, a, key), PreviewID: p.ID}
	for _, i := range items {
		c.Selected = append(c.Selected, p.Options[i].ID)
	}
	return c
}

func admit(t *testing.T, a *App, c ImportCommand) Job {
	t.Helper()
	j, err := a.SubmitImport(t.Context(), c)
	if err != nil || j.Kind != "import" || j.ID != jobID(c.RequestKey) || j.State != "queued" || j.Revision != 1 || len(j.Items) != len(c.Selected) {
		t.Fatal("没有按选择完整签收", err)
	}
	return j
}

func TestSelectedImportReceiptAndRestart(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	var cmd ImportCommand
	var j Job
	t.Run("任务签收后停服", func(t *testing.T) {
		a := openApp(t, dir)
		defer closeApp(t, a)
		defer a.Stop()
		p := preview(t, a, "1")
		cmd = selectionCommand(t, a, p, "2", 2, 0)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var err error
		j, err = a.SubmitImport(ctx, cmd)
		cancel()
		if err != nil || j.State != "queued" || j.Kind != "import" || len(j.Items) != 2 {
			t.Fatal("未签收本次两项", err)
		}
		b, err := json.Marshal(j)
		if err != nil || bytes.Contains(b, []byte("端口")) || bytes.Contains(b, []byte(cmd.RequestKey)) || bytes.Contains(b, []byte(cmd.PreviewID)) {
			t.Fatal("公开回执含内部记录")
		}
		snap, err := a.data.ReadSnapshot("tasks", j.ID)
		if err != nil || bytes.Contains(snap.Body, []byte("90 分钟")) || bytes.Contains(snap.Body, []byte("缺少消息")) || !bytes.Contains(snap.Body, []byte("预算还没定")) || !bytes.Contains(snap.Body, []byte("没换端口")) {
			t.Fatal("未精确冻结确认的两条原话", err)
		}
		if _, ok := a.previews[p.ID]; ok {
			t.Error("签收后还持有未选择内容")
		}
		status, err := a.Permissions()
		if err != nil || len(status.Grants) != 1 || status.Grants[0].Action != "store" || status.Grants[0].Count != 2 {
			t.Error("应当仅有两项保存许可", err)
		}
		again, err := a.SubmitImport(t.Context(), cmd)
		if err != nil || !reflect.DeepEqual(j, again) {
			t.Fatal("重交未去重", err)
		}
		conflict := cmd
		conflict.Selected = []string{p.Options[0].ID}
		if _, err := a.SubmitImport(t.Context(), conflict); !errors.Is(err, ErrConflict) {
			t.Fatal("异参未冲突", err)
		}
		if _, err := a.Submit(t.Context(), DemoCommand{RequestKey: cmd.RequestKey}); !errors.Is(err, ErrConflict) {
			t.Fatal("允许跨类型混用同一键")
		}
	})
	if j.ID == "" {
		t.FailNow()
	}
	synctest.Test(t, func(t *testing.T) {
		a := openApp(t, dir)
		defer closeApp(t, a)
		stop := runWorker(t, a)
		defer stop()
		done := jobNow(t, a, j.ID, "completed")
		if done.Items[0].Outcome != "done" || done.Items[1].Outcome != "done" || done.Revision != 4 {
			t.Fatal("逐项进度异常", done.Items)
		}
		again, err := a.SubmitImport(t.Context(), cmd)
		if err != nil || !reflect.DeepEqual(done, again) {
			t.Fatal("任务签收重启后失效", err)
		}
		snap, err := a.data.ReadSnapshot("tasks", done.ID)
		if err != nil || bytes.Contains(snap.Body, []byte("预算还没定")) || bytes.Contains(snap.Body, []byte("没换端口")) {
			t.Fatal("最新任务仍长期复制已归档的原话")
		}
		another := preview(t, a, "3")
		second := admit(t, a, selectionCommand(t, a, another, "4", 0, 2))
		repeated := jobNow(t, a, second.ID, "completed")
		if repeated.Items[0].Outcome != "reused" || repeated.Items[1].Outcome != "reused" {
			t.Fatal("原样重导重复归档")
		}
		for _, area := range []string{"archive", "writes"} {
			if ids, err := a.data.SnapshotIDs(area); err != nil || len(ids) != 2 {
				t.Fatal("未隔离未选内容或重复发布", area, err)
			}
		}
	})
}

func TestImportRejectsUnknownSelections(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	a := openApp(t, dir)
	defer closeApp(t, a)
	defer a.Stop()
	p := preview(t, a, "1")
	c := selectionCommand(t, a, p, "2", 0)
	for _, ids := range [][]string{nil, {""}, {strings.Repeat("e", 64)}, {p.Options[0].ID, p.Options[0].ID}} {
		bad := c
		bad.Selected = ids
		if _, err := a.SubmitImport(t.Context(), bad); !errors.Is(err, ErrInvalid) {
			t.Fatal("接收了无效选择", err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "sources")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("非法选择也建库")
	}
	revoke := RevokeCommand{Decision: decide(t, a, "3"), Grant: p.ID}
	if _, err := a.Revoke(t.Context(), revoke); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SubmitImport(t.Context(), c); !errors.Is(err, ErrExpired) {
		t.Fatal("收回临时许可后仍签收", err)
	}
	if list, err := a.Jobs(); err != nil || len(list.Jobs) != 0 {
		t.Fatal("拒绝后出现任务")
	}
}

func TestImportCancelRevokeAndConflict(t *testing.T) {
	for _, mode := range []string{"skip", "stop", "revoke", "conflict"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				t.Setenv("LOCALAPPDATA", t.TempDir())
				root := t.TempDir()
				a := openApp(t, root)
				defer closeApp(t, a)
				defer a.Stop()
				p := preview(t, a, "1")
				j := admit(t, a, selectionCommand(t, a, p, "2", 0, 1))
				r, _, err := a.load(j.ID)
				if err != nil {
					t.Fatal(err)
				}
				b, err := r.batch()
				if err != nil {
					t.Fatal(err)
				}
				file := filepath.Join(root, "sources", "example", b.Records[0].Ref.ID, "对话.md")
				expected := []Item{{Outcome: "skipped", Reason: "cancelled"}, {Outcome: "done"}}
				state := "completed"
				switch mode {
				case "skip", "stop":
					cancel := CancelCommand{RequestKey: secondKey, ExpectedRevision: j.Revision, Item: 1}
					if mode == "stop" {
						cancel.Item = 0
						cancel.All = true
						expected[1] = expected[0]
						state = "cancelled"
					}
					if _, err := a.Cancel(t.Context(), j.ID, cancel); err != nil {
						t.Fatal(err)
					}
				case "revoke":
					if _, err := a.Revoke(t.Context(), RevokeCommand{Decision: decide(t, a, "3"), Grant: b.Grant}); err != nil {
						t.Fatal(err)
					}
					expected[0] = Item{Outcome: "failed", Reason: "permission"}
					expected[1] = expected[0]
				case "conflict":
					if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(file, []byte("人工笔记"), 0600); err != nil {
						t.Fatal(err)
					}
					expected[0] = Item{Outcome: "failed", Reason: "file_conflict"}
				}
				end := runWorker(t, a)
				defer end()
				got := jobNow(t, a, j.ID, state)
				if !reflect.DeepEqual(got.Items, expected) {
					t.Fatalf("进度不符 %+v", got.Items)
				}
				data, err := os.ReadFile(file)
				if mode == "conflict" && string(data) != "人工笔记" || mode != "conflict" && !errors.Is(err, os.ErrNotExist) {
					t.Fatal("误触受保护目标")
				}
				r, _, err = a.load(j.ID)
				if err != nil {
					t.Fatal(err)
				}
				for i, item := range expected {
					if (r.Material[i] != nil) != (item.Outcome == "failed") {
						t.Fatal("失败项失去了重试输入，或完成项未释放正文")
					}
				}
			})
		})
	}
}

func TestImportInputCorruptionIsIsolated(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	p := preview(t, a, "1")
	j := admit(t, a, selectionCommand(t, a, p, "2", 0))
	r, _, err := a.load(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	r.State = "running"
	if !r.valid(j.ID, j.Revision+1) {
		t.Fatal("反例对照组进度不合法")
	}
	r.Material[0].Messages[0].Text = "不在选定的证据内"
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.data.SaveSnapshot("tasks", j.ID, j.Revision, b); err != nil {
		t.Fatal(err)
	}
	if _, err := a.GetJob(j.ID); !errors.Is(err, ErrIsolated) {
		t.Fatal("被更改的原文仍可执行", err)
	}
}
