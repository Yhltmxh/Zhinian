package app

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
)

func TestDirectorySelection(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := t.TempDir()
	a := openApp(t, root)
	defer closeApp(t, a)
	ctx := t.Context()
	empty, err := a.Directories(ctx)
	if err != nil || empty.Vault != (Directory{}) || empty.Sources != (Directory{}) {
		t.Fatal("未挂载目录可读", err)
	}
	for _, dir := range []string{"vault", "sources"} {
		name := filepath.Join(root, dir)
		if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("查询创建了库")
		}
		if err := os.Mkdir(name, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(name, "同名.md"), []byte("# "+dir+"\n保密文字"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	loc, err := a.Directories(ctx)
	if err != nil || !digestID.MatchString(loc.Vault.ID) || !digestID.MatchString(loc.Sources.ID) || loc.Vault.ID == loc.Sources.ID || loc.Vault.Grant != "" || loc.Sources.Grant != "" || loc.Vault.Name != "vault" || loc.Sources.Name != "sources" {
		t.Fatal("无法辨认挂载", err)
	}
	data, err := json.Marshal(loc)
	if err != nil || strings.Contains(string(data), root) || strings.Contains(string(data), "同名") || strings.Contains(string(data), "保密") {
		t.Fatal("选择前泄露了路径或文件")
	}
	c := DirectoryCommand{Decision: decide(t, a, "1"), Kind: "vault", ID: loc.Vault.ID}
	for _, bad := range []DirectoryCommand{{Decision: c.Decision, Kind: "sources", ID: c.ID}, {Decision: c.Decision, Kind: "private", ID: c.ID}, {Decision: c.Decision, Kind: c.Kind, ID: "../vault"}} {
		if _, err := a.AllowDirectory(ctx, bad); err == nil {
			t.Fatal("错误位置仍授予读权")
		}
	}
	r, err := a.AllowDirectory(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := a.AllowDirectory(ctx, c); err != nil || again != r {
		t.Fatal("同键重交未返回相同决定", err)
	}
	authorized, err := a.Directories(ctx)
	if err != nil || authorized.Vault.Grant != r.ID || authorized.Sources.Grant != "" || authorized.Head.Revision != 1 {
		t.Fatal("授权串到了另一个库")
	}
	for _, bad := range []ScanCommand{
		{Kind: "sources", ID: loc.Sources.ID, Grant: r.ID},
		{Kind: "vault", ID: loc.Sources.ID, Grant: r.ID},
		{Kind: "vault", ID: loc.Vault.ID, Grant: ""},
		{Kind: "vault", ID: loc.Vault.ID, Grant: r.ID, Selected: "同名.md"},
	} {
		if view, err := a.ScanDirectory(ctx, bad); err == nil || len(view.Notes) > 0 || view.Page != nil {
			t.Fatal("越权列出或打开文件")
		}
	}
	cmd := ScanCommand{Kind: "vault", ID: loc.Vault.ID, Grant: r.ID}
	view, err := a.ScanDirectory(ctx, cmd)
	if err != nil || view.ID != cmd.ID || view.Grant != cmd.Grant || view.Page != nil || len(view.Notes) != 1 || view.Notes[0].Properties.Title != "vault" {
		t.Fatal("无法发现可读笔记", err)
	}
	cmd.Selected = view.Notes[0].ID
	page, err := a.ScanDirectory(ctx, cmd)
	if err != nil || page.Page == nil || page.Page.Text != "# vault\n保密文字" || page.OriginalID != "" {
		t.Fatal("打开不符", err)
	}
	if err := os.WriteFile(filepath.Join(root, "vault", "同名.md"), []byte("新的内容"), 0600); err != nil {
		t.Fatal(err)
	}
	if old, err := a.ScanDirectory(ctx, cmd); !errors.Is(err, ErrConflict) || old.Page != nil || len(old.Notes) != 0 {
		t.Fatal("文件已变更仍展示旧版本", err)
	}
	if _, err := a.Revoke(ctx, RevokeCommand{Decision: decide(t, a, "2"), Grant: r.ID}); err != nil {
		t.Fatal(err)
	}
	if old, err := a.ScanDirectory(ctx, cmd); !errors.Is(err, ErrDenied) || old.Page != nil {
		t.Fatal("撤权后仍读取", err)
	}
	a.Stop()
	if _, err := a.ScanDirectory(ctx, cmd); !errors.Is(err, ErrStopped) {
		t.Fatal("停服仍扫描", err)
	}
}

func TestPublicationLinkRequiresBothGrants(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		a := openApp(t, root)
		defer closeApp(t, a)
		stop := runWorker(t, a)
		defer stop()
		p := preview(t, a, "1")
		j := admit(t, a, selectionCommand(t, a, p, "2", 0))
		jobNow(t, a, j.ID, "completed")
		list, err := a.Archives(ctx)
		if err != nil || len(list.Rows) != 1 {
			t.Fatal(err)
		}
		row := list.Rows[0].ID
		loc, err := a.Directories(ctx)
		if err != nil || loc.Sources.ID == "" {
			t.Fatal(err)
		}
		r, err := a.AllowDirectory(ctx, DirectoryCommand{Decision: decide(t, a, "3"), Kind: "sources", ID: loc.Sources.ID})
		if err != nil {
			t.Fatal(err)
		}
		cmd := ScanCommand{Kind: "sources", ID: loc.Sources.ID, Grant: r.ID}
		index, err := a.ScanDirectory(ctx, cmd)
		if err != nil || len(index.Notes) != 1 || index.OriginalID != "" {
			t.Fatal("目录无效", err)
		}
		cmd.Selected = index.Notes[0].ID
		check := func(expected string) {
			t.Helper()
			got, err := a.ScanDirectory(ctx, cmd)
			if err != nil || got.Page == nil || got.OriginalID != expected || !strings.Contains(got.Page.Text, "预算还没定") {
				t.Fatal("阅读版与原话关联不符合权限", err)
			}
		}
		check("")
		read, err := a.AllowRead(ctx, ReadCommand{Decision: decide(t, a, "4"), Selected: []string{row}})
		if err != nil {
			t.Fatal(err)
		}
		check(row)
		if _, err := a.Revoke(ctx, RevokeCommand{Decision: decide(t, a, "5"), Grant: read.ID}); err != nil {
			t.Fatal(err)
		}
		check("")
	})
}

func TestCancelDirectoryScan(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.Directories(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestScanCapacityAndStop(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	first, done, err := a.startScan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.startScan(t.Context()); !errors.Is(err, ErrScanning) {
		t.Fatal("能同时读入两份整库", err)
	}
	done()
	if first.Err() == nil {
		t.Fatal("没有释放上一轮检查")
	}
	next, release, err := a.startScan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	a.Stop()
	if !errors.Is(next.Err(), context.Canceled) {
		t.Fatal("停止服务时没有中止目录扫描")
	}
}

func TestUnclearDirectoryNameIsolated(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := t.TempDir()
	a := openApp(t, root)
	defer closeApp(t, a)
	defer a.Stop()
	bad := filepath.Join(t.TempDir(), "\u00a0")
	for _, n := range []string{bad, filepath.Join(root, "vault")} {
		if err := os.Mkdir(n, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.data.OpenSources(bad, false); err != nil {
		t.Fatal(err)
	}
	loc, err := a.Directories(t.Context())
	if err != nil || loc.Vault.Name != "vault" || loc.Sources != (Directory{}) {
		t.Fatal("不可辨认的名称影响正常授权范围或仍可选择", err)
	}
}

func TestAbsentReadingCannotRetargetSameName(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		a := openApp(t, root)
		defer closeApp(t, a)
		stop := runWorker(t, a)
		defer stop()
		p := preview(t, a, "1")
		jobNow(t, a, admit(t, a, selectionCommand(t, a, p, "2", 0, 2)).ID, "completed")
		dirs, err := a.Directories(ctx)
		if err != nil {
			t.Fatal(err)
		}
		cmd := DirectoryCommand{Decision: decide(t, a, "3"), Kind: "sources", ID: dirs.Sources.ID}
		grant, err := a.AllowDirectory(ctx, cmd)
		if err != nil {
			t.Fatal(err)
		}
		open := ScanCommand{Kind: cmd.Kind, ID: cmd.ID, Grant: grant.ID}
		list, err := a.ScanDirectory(ctx, open)
		if err != nil || len(list.Notes) != 2 {
			t.Fatal("没有生成两份阅读版", err)
		}
		keep, missing := list.Notes[0], list.Notes[1]
		dir := filepath.Join(root, "sources")
		text := "[[对话]] [确切位置](" + keep.Path + ")"
		if err := os.WriteFile(filepath.Join(dir, "索引.md"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		list, err = a.ScanDirectory(ctx, open)
		if err != nil || len(list.Notes) != 3 {
			t.Fatal(err)
		}
		for _, n := range list.Notes {
			if n.Path == "索引.md" {
				open.Selected = n.ID
			}
		}
		for i := range 2 {
			if i == 1 {
				if err := os.Rename(filepath.Join(dir, missing.Path), filepath.Join(root, "移出的阅读版.md")); err != nil {
					t.Fatal(err)
				}
			}
			v, err := a.ScanDirectory(ctx, open)
			if err != nil || v.Missing != i || v.Page == nil || len(v.Page.Links) != 2 {
				t.Fatal("阅读版失联状态不符", err)
			}
			if x, y := v.Page.Links[0], v.Page.Links[1]; x.State != "ambiguous" || x.ID != "" || y.State != "note" || y.ID != keep.ID {
				t.Fatal("同名误连或干扰明确位置", i)
			}
			if b, err := json.Marshal(v); err != nil || i == 1 && strings.Contains(string(b), missing.Path) {
				t.Fatal("响应泄露了失联位置")
			}
		}
	})
}
