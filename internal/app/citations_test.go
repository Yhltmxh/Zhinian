package app

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/Yhltmxh/Zhinian/internal/library"
)

// 从真实任务回执获取合成消息，只允许从主库跳转到被许可的版本。
func citedExample(t *testing.T, a *App) (ArchiveDetail, string) {
	t.Helper()
	ctx := t.Context()
	p := preview(t, a, "1")
	j := admit(t, a, selectionCommand(t, a, p, "2", 0))
	jobNow(t, a, j.ID, "completed")
	list, err := a.Archives(ctx)
	if err != nil || len(list.Rows) != 1 {
		t.Fatal("归档失败", err)
	}
	id := list.Rows[0].ID
	r, err := a.AllowRead(ctx, ReadCommand{Decision: decide(t, a, "3"), Selected: []string{id}})
	if err != nil {
		t.Fatal(err)
	}
	original, err := a.Original(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return original, r.ID
}

func citationLine(v ArchiveDetail, n int) string {
	return fmt.Sprintf("依据 %s@V%s/M%d@%s\n", v.Ref.ID, v.Ref.Version, n, v.Marks[n-1].Version)
}

func mountNote(t *testing.T, a *App, key string) ScanCommand {
	t.Helper()
	loc, err := a.Directories(t.Context())
	if err != nil || loc.Vault.ID == "" {
		t.Fatal("无法选择主库", err)
	}
	grant := loc.Vault.Grant
	if grant == "" {
		r, err := a.AllowDirectory(t.Context(), DirectoryCommand{Decision: decide(t, a, key), Kind: "vault", ID: loc.Vault.ID})
		if err != nil {
			t.Fatal(err)
		}
		grant = r.ID
	}
	return ScanCommand{Kind: "vault", ID: loc.Vault.ID, Grant: grant}
}

func TestVaultCitationRechecksBothReadDecisions(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := t.TempDir()
	path := filepath.Join(root, "vault", "计划.md")
	if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		a := openApp(t, root)
		defer closeApp(t, a)
		defer runWorker(t, a)()
		v, read := citedExample(t, a)
		line := citationLine(v, 2)
		fake := strings.Replace(line, "/M2@", "/M1@", 1)
		text := "# 计划\n" + citationLine(v, 1) + line + fake
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		base := mountNote(t, a, "4")
		list, err := a.ScanDirectory(ctx, base)
		if err != nil || len(list.Notes) != 1 || len(list.Citations) > 0 {
			t.Fatal("列文件不应交付原话", err)
		}
		open := base
		open.Selected = list.Notes[0].ID
		page := func(cmd ScanCommand) DirectoryView {
			t.Helper()
			view, err := a.ScanDirectory(ctx, cmd)
			if err != nil || view.Page == nil || view.Page.Text != text || len(view.Citations) != 3 || view.CitationsLimited {
				t.Fatal("引用清单与原文不符", err)
			}
			return view
		}
		checkHints := func(view DirectoryView, grant string) {
			t.Helper()
			data, err := json.Marshal(view)
			if err != nil || strings.Contains(string(data), v.Input.Title) || strings.Contains(string(data), v.ID) || strings.Contains(string(data), "预算还没定") {
				t.Fatal("仅列引用时已泄露原话或清单定位")
			}
			for _, hint := range view.Citations {
				if hint.Grant != grant || hint.Quote != nil || hint.OriginalID != "" {
					t.Fatal("依据未按当前读权交付")
				}
			}
		}
		checkHints(page(open), read)
		reject := func(cmd ScanCommand, expected error) {
			t.Helper()
			view, err := a.ScanDirectory(ctx, cmd)
			if !errors.Is(err, expected) || view.Page != nil || len(view.Citations) > 0 {
				t.Fatal("失效或无效指令仍交付内容", err)
			}
		}
		for _, n := range []int{-1, 0, 4, 129} {
			bad := open
			bad.Cite = &CiteCommand{Number: n, Grant: read}
			reject(bad, ErrInvalid)
		}
		noPage := base
		noPage.Cite = &CiteCommand{Number: 2, Grant: read}
		reject(noPage, ErrInvalid)
		cmd := open
		cmd.Cite = noPage.Cite
		via := cmd
		via.Via = &library.LinkOrigin{From: open.Selected, Number: 1}
		reject(via, ErrInvalid)
		source := cmd
		source.Kind = "sources"
		reject(source, ErrInvalid)
		missing := open
		missing.Cite = &CiteCommand{Number: 1}
		reject(missing, ErrInvalid)
		mistaken := open
		mistaken.Cite = &CiteCommand{Number: 3, Grant: read}
		rejected := page(mistaken)
		if rejected.Citations[2].Grant != "" || rejected.Citations[2].Quote != nil {
			t.Fatal("抄错位置仍有原话")
		}
		got := page(cmd)
		second := got.Citations[1]
		if second.Quote == nil || second.OriginalID != v.ID || second.Quote.Text != v.Input.Messages[1].Text || second.Quote.Role != "user" || second.Quote.Title != v.Input.Title || got.Citations[0].Quote != nil || got.Citations[2].Quote != nil {
			t.Fatal("只应交付第二条消息")
		}
		if err := a.ConfirmDelivery(ctx, got); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Revoke(ctx, RevokeCommand{Decision: decide(t, a, "5"), Grant: read}); err != nil {
			t.Fatal(err)
		}
		if err := a.ConfirmDelivery(ctx, got); !errors.Is(err, ErrDenied) {
			t.Fatal("撤销原话后仍可交付", err)
		}
		checkHints(page(open), "")
		checkHints(page(cmd), "")
		renewed, err := a.AllowRead(ctx, ReadCommand{Decision: decide(t, a, "6"), Selected: []string{v.ID}})
		if err != nil {
			t.Fatal(err)
		}
		reject(cmd, ErrConflict)
		cmd.Cite.Grant = renewed.ID
		again := page(cmd)
		if again.Citations[1].Quote == nil {
			t.Fatal("新许可未生效")
		}
		if err := os.WriteFile(path, []byte(line), 0600); err != nil {
			t.Fatal(err)
		}
		reject(cmd, ErrConflict)
		if _, err := a.Revoke(ctx, RevokeCommand{Decision: decide(t, a, "7"), Grant: base.Grant}); err != nil {
			t.Fatal(err)
		}
		if err := a.ConfirmDelivery(ctx, again); !errors.Is(err, ErrDenied) {
			t.Fatal("撤销主库授权后仍可交付", err)
		}
		reject(cmd, ErrDenied)
	})
}
