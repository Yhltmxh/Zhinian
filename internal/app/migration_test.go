package app

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/Yhltmxh/Zhinian/internal/library"
	"github.com/Yhltmxh/Zhinian/internal/local"
)

// 只观察本用例创建的合成副本和测试夹具。连相对位置一起比，避免误把重写或新增索引视为只读。
func sampleFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	dir := os.DirFS(root)
	err := fs.WalkDir(dir, ".", func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := fs.ReadFile(dir, path)
		files[path] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestMigrateLibrariesAndReadVaultAlone(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data := t.TempDir()
	notes := filepath.Join(data, "vault")
	sources := filepath.Join(data, "sources")
	src := filepath.Join("testdata", "vault")
	if err := os.CopyFS(notes, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	original := sampleFiles(t, src)
	var read string
	synctest.Test(t, func(t *testing.T) {
		a := openApp(t, data)
		defer closeApp(t, a)
		defer runWorker(t, a)()
		var v ArchiveDetail
		v, read = citedExample(t, a)
		if v.Input.Messages[1].Role != "user" {
			t.Fatal("内置样本不匹配")
		}
	})
	before := sampleFiles(t, sources)
	if len(before) != 1 {
		t.Fatal("未能核对单份资料")
	}
	test := func(label, data, notes, sources, grant string) {
		t.Run(label, func(t *testing.T) {
			ctx := t.Context()
			// 内置子目录走默认选择。只有已迁到数据目录外的根才是显式挂载。
			vaultArg, sourceArg := notes, sources
			if notes == filepath.Join(data, "vault") {
				vaultArg = ""
			}
			if sources == filepath.Join(data, "sources") {
				sourceArg = ""
			}
			d, err := local.OpenWorkspace(data, vaultArg, sourceArg)
			if err != nil {
				t.Fatal(err)
			}
			a := New(d)
			defer closeApp(t, a)
			cmd := mountNote(t, a, "4")
			list, err := a.ScanDirectory(ctx, cmd)
			if err != nil || len(list.Notes) != 3 || list.Attachments != 1 || list.Skipped != 0 {
				t.Fatal("无法重新发现主题或附件", err)
			}
			network := 0
			for _, n := range list.Notes {
				if n.Properties.Domain == "计算机网络" {
					network++
				}
				if n.Path == "项目/知年试用.md" {
					cmd.Selected = n.ID
				}
			}
			if network != 2 || cmd.Selected == "" {
				t.Fatal("领域或路径变化")
			}
			page, err := a.ScanDirectory(ctx, cmd)
			if err != nil || page.Page == nil || len(page.Page.Links) != 1 || len(page.Citations) != 1 || page.Citations[0].Grant != grant || page.Citations[0].Quote != nil {
				t.Fatal("主库原件或跨库许可不符", err)
			}
			request := cmd
			request.Cite = &CiteCommand{Number: 1, Grant: read}
			cited, err := a.ScanDirectory(ctx, request)
			if err != nil || len(cited.Citations) != 1 || cited.Citations[0].Grant != grant || (cited.Citations[0].Quote != nil) != (grant != "") {
				t.Fatal("未按原资料库和本地权限处理", err)
			}
			if grant != "" && cited.Citations[0].Quote.Role != "user" {
				t.Fatal("引用未指向用户决定")
			}
			cmd.Via = &library.LinkOrigin{From: cmd.Selected, Number: 1}
			cmd.Selected = page.Page.Links[0].ID
			tcp, err := a.ScanDirectory(ctx, cmd)
			if err != nil || tcp.Page == nil || len(tcp.Page.Links) != 2 || tcp.Page.Links[0].State != "attachment" || tcp.Page.Links[0].Path != "计算机网络/附件/实验记录.txt" || tcp.Page.Links[1].State != "note" {
				t.Fatal("主题、附件或其他笔记不可定位", err)
			}
			if !maps.Equal(sampleFiles(t, notes), original) {
				t.Fatal("生成额外文件或修改了主库原件")
			}
			if sources != "" && !maps.Equal(sampleFiles(t, sources), before) {
				t.Fatal("修改了阅读版")
			}
		})
	}
	test("原位置", data, notes, sources, read)
	move := func(path string) string {
		t.Helper()
		moved := filepath.Join(t.TempDir(), "独立目录")
		if err := os.Rename(path, moved); err != nil {
			t.Fatal(err)
		}
		return moved
	}
	notes = move(notes)
	test("只迁移主库", data, notes, sources, read)
	sources = move(sources)
	test("再迁移资料库", data, notes, sources, read)
	test("重启未接资料库", data, notes, "", "")
	copyVault := filepath.Join(t.TempDir(), "只复制主库")
	if err := os.CopyFS(copyVault, os.DirFS(notes)); err != nil {
		t.Fatal(err)
	}
	test("主库副本没有私有配置", t.TempDir(), copyVault, "", "")
	other := filepath.Join(t.TempDir(), "同名副本")
	if err := os.CopyFS(other, os.DirFS(sources)); err != nil {
		t.Fatal(err)
	}
	test("资料库副本不是原挂载", data, notes, other, "")
}
