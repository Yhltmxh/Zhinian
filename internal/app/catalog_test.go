package app

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
)

func TestArchiveBrowserConsent(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := t.TempDir()
	var id, unselected string
	var read ReadCommand
	var grant string
	synctest.Test(t, func(t *testing.T) {
		a := openApp(t, root)
		defer closeApp(t, a)
		stop := runWorker(t, a)
		defer stop()
		p := preview(t, a, "1")
		j := admit(t, a, selectionCommand(t, a, p, "2", 0, 2))
		jobNow(t, a, j.ID, "completed")
		catalog, err := a.Archives(t.Context())
		if err != nil || len(catalog.Rows) != 2 || catalog.Rows[0].State != "locked" || catalog.Rows[0].Number != 1 || catalog.Rows[1].Number != 2 || catalog.Rows[0].JobID != j.ID {
			t.Fatal("未授权清单不符", err)
		}
		id, unselected = catalog.Rows[0].ID, catalog.Rows[1].ID
		if id == p.Options[0].ID || unselected == p.Options[2].ID {
			t.Fatal("未获阅读许可时暴露了原文版本指纹")
		}
		b, err := json.Marshal(catalog)
		if err != nil || strings.Contains(string(b), "title") || strings.Contains(string(b), "messages") || strings.Contains(string(b), "预算") {
			t.Fatal("未授权清单含标题、消息数或原文")
		}
		if got, err := a.Original(t.Context(), id); !errors.Is(err, ErrDenied) || len(got.Input.Messages) > 0 {
			t.Fatal("未经许可展示原文", err)
		}
		read = ReadCommand{Decision: decide(t, a, "3"), Selected: []string{id}}
		published, err := a.AllowRead(t.Context(), read)
		if err != nil {
			t.Fatal(err)
		}
		grant = published.ID
		listing, err := a.Archives(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(listing)
		if err != nil || strings.Count(string(encoded), `"readGrant":"`+grant+`"`) != 1 {
			t.Fatal("无法从已获准的会话核对阅读许可", err)
		}
		again, err := a.AllowRead(t.Context(), read)
		if err != nil || again != published {
			t.Fatal("重交产生另一份许可", err)
		}
		got, err := a.Original(t.Context(), id)
		if err != nil || got.Input.Title != p.Options[0].Title || len(got.Input.Messages) != 4 || got.Input.Messages[1].Role != "user" || got.Input.Messages[1].At != "" || !strings.Contains(got.Input.Messages[1].Text, "预算还没定") {
			t.Fatal("原话、时间或角色错误", err)
		}
		if _, err := a.Original(t.Context(), unselected); !errors.Is(err, ErrDenied) {
			t.Fatal("读取范围越界", err)
		}
		if _, err := a.Original(t.Context(), p.Options[1].ID); !errors.Is(err, ErrNotFound) {
			t.Fatal("未选的会话出现在档案中", err)
		}
	})
	if id == "" {
		t.FailNow()
	}
	synctest.Test(t, func(t *testing.T) {
		a := openApp(t, root)
		defer closeApp(t, a)
		stop := runWorker(t, a)
		defer stop()
		if _, err := a.Original(t.Context(), id); err != nil {
			t.Fatal("原读权未恢复", err)
		}
		p := preview(t, a, "4")
		j := admit(t, a, selectionCommand(t, a, p, "5", 0, 2))
		jobNow(t, a, j.ID, "completed")
		catalog, err := a.Archives(t.Context())
		if err != nil || len(catalog.Rows) != 2 || catalog.Rows[0].Title != p.Options[0].Title || catalog.Rows[0].State != "available" || catalog.Rows[1].ID != unselected || catalog.Rows[1].State != "locked" {
			t.Fatal("重连后权限变化或重复展示", err)
		}
		if _, err := a.Revoke(t.Context(), RevokeCommand{Decision: decide(t, a, "6"), Grant: grant}); err != nil {
			t.Fatal(err)
		}
		if old, err := a.AllowRead(t.Context(), read); err != nil || !old.Revoked {
			t.Fatal("重交恢复已撤销读权", err)
		}
		revoked, err := a.Archives(t.Context())
		if err != nil || revoked.Rows[0].Title != "" || revoked.Rows[0].State != "locked" {
			t.Fatal("撤销后仍展示标题")
		}
	})
}

func TestArchiveReadRejectsUnconfirmedScope(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	p := preview(t, a, "1")
	admit(t, a, selectionCommand(t, a, p, "2", 0, 1))
	c := ReadCommand{Decision: decide(t, a, "3")}
	before, err := a.Permissions()
	if err != nil {
		t.Fatal(err)
	}
	for _, items := range [][]string{nil, {"../../unsafe"}, {p.Options[0].ID, p.Options[0].ID}, {p.Options[1].ID}, {strings.Repeat("d", 64)}} {
		c.Selected = items
		if _, err := a.AllowRead(t.Context(), c); !errors.Is(err, ErrInvalid) {
			t.Fatal("接受未证实的阅读范围", err)
		}
	}
	after, err := a.Permissions()
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("拒绝后权限发生变化", err)
	}
}

func TestArchiveSeparatesDamagedAndLocked(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		a := openApp(t, t.TempDir())
		defer closeApp(t, a)
		stop := runWorker(t, a)
		defer stop()
		p := preview(t, a, "1")
		j := admit(t, a, selectionCommand(t, a, p, "2", 0, 1, 2))
		jobNow(t, a, j.ID, "completed")
		rows, err := a.Archives(t.Context())
		if err != nil || len(rows.Rows) != 3 {
			t.Fatal("未返回归档清单", err)
		}
		c := ReadCommand{Decision: decide(t, a, "3"), Selected: []string{rows.Rows[0].ID, rows.Rows[1].ID}}
		dup := ReadCommand{Decision: c.Decision, Selected: []string{c.Selected[0], c.Selected[0]}}
		if _, err := a.AllowRead(t.Context(), dup); !errors.Is(err, ErrInvalid) {
			t.Fatal("重复阅读对象", err)
		}
		if _, err := a.AllowRead(t.Context(), c); err != nil {
			t.Fatal(err)
		}
		first, err := a.Original(t.Context(), c.Selected[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.data.SaveSnapshot("archive", first.Ref.ID, 2, []byte("{}")); err != nil {
			t.Fatal(err)
		}
		if _, err := a.data.SaveSnapshot("tasks", jobID(demoKey), 0, []byte("{}")); err != nil {
			t.Fatal(err)
		}
		result, err := a.Archives(t.Context())
		if err != nil || len(result.Rows) != 3 || result.Isolated != 1 || result.Rows[0].State != "unavailable" || result.Rows[0].Title != "" || result.Rows[1].State != "available" || result.Rows[2].State != "locked" {
			t.Fatal("归档清单没有分开记录丢失、可读和未授权", err)
		}
		if detail, err := a.Original(t.Context(), c.Selected[0]); !errors.Is(err, ErrStorage) || detail.Input.Title != "" {
			t.Fatal("展示了损坏的记录", err)
		}
	})
}

func TestArchiveRowOutlivesTaskSelection(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	ctx := t.Context()
	a := openApp(t, dir)
	defer closeApp(t, a)
	defer a.Stop()
	first := admit(t, a, selectionCommand(t, a, preview(t, a, "1"), "2", 0))
	if err := a.runJob(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	second := admit(t, a, selectionCommand(t, a, preview(t, a, "3"), "4", 0))
	if err := a.runJob(ctx, second.ID); err != nil {
		t.Fatal(err)
	}

	// 先只能根据复用任务定位，随后原任务恢复，展示引用更新，已作的决定仍须能核对。
	record := filepath.Join(dir, "private", "tasks", first.ID)
	away := filepath.Join(dir, "away")
	if err := os.Rename(record, away); err != nil {
		t.Fatal(err)
	}
	list, err := a.Archives(ctx)
	if err != nil || len(list.Rows) != 1 || list.Rows[0].JobID != second.ID {
		t.Fatal("复用项不能独立定位", err)
	}
	id := list.Rows[0].ID
	c := ReadCommand{Decision: decide(t, a, "5"), Selected: []string{id}}
	allow, err := a.AllowRead(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(away, record); err != nil {
		t.Fatal(err)
	}
	after, err := a.Archives(ctx)
	if err != nil || len(after.Rows) != 1 || after.Rows[0].JobID != first.ID || after.Rows[0].ID != id {
		t.Fatal("原任务恢复改变了选择编号", err)
	}
	if again, err := a.AllowRead(ctx, c); err != nil || again != allow {
		t.Fatal("原决定无法核对", err)
	}
	if _, err := a.Original(ctx, id); err != nil {
		t.Fatal("原编号不能定位已获准原话", err)
	}
	if _, err := a.Revoke(ctx, RevokeCommand{Decision: decide(t, a, "6"), Grant: allow.ID}); err != nil {
		t.Fatal(err)
	}
	if old, err := a.AllowRead(ctx, c); err != nil || !old.Revoked {
		t.Fatal("撤销后无法核对先前决定", err)
	}
}
