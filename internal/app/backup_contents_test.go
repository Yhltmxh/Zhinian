package app

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/archive"
	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func backupChoice(t *testing.T, a *App, key string, scope policy.BackupScope) policy.BackupPermit {
	t.Helper()
	c := decide(t, a, key).command(policy.Backup)
	c.Backup = &scope
	r, _, err := a.policy.Decide(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	return policy.BackupPermit{Scope: scope, Grant: r.ID, RequestKey: c.RequestKey}
}

func readBackupPackage(t *testing.T, raw []byte) map[string][]byte {
	t.Helper()
	files, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	result := map[string][]byte{}
	for _, file := range files.File {
		src, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(src)
		if err = errors.Join(err, src.Close()); err != nil {
			t.Fatal(err)
		}
		result[file.Name] = data
	}
	return result
}

func runOneJob(t *testing.T, a *App, j Job) {
	t.Helper()
	if err := a.runJob(t.Context(), j.ID); err != nil {
		t.Fatal(err)
	}
	if current, err := a.GetJob(j.ID); err != nil || current.State != "completed" {
		t.Fatal("合成任务未完成", err)
	}
}

func TestBackupIncludesOnlyApprovedRecords(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	a := openApp(t, root)
	defer closeApp(t, a)
	defer a.Stop()
	ctx := t.Context()
	demo := submitDemo(t, a, demoKey, false)
	runOneJob(t, a, demo)
	p := preview(t, a, "1")
	mixed := admit(t, a, selectionCommand(t, a, p, "2", 0, 2))
	runOneJob(t, a, mixed)
	listing, err := a.Archives(ctx)
	if err != nil || len(listing.Rows) != 2 {
		t.Fatal(err)
	}
	_, err = a.AllowRead(ctx, ReadCommand{Decision: decide(t, a, "3"), Selected: []string{listing.Rows[0].ID}})
	if err != nil {
		t.Fatal(err)
	}
	index, _, err := a.archiveIndex(ctx)
	if err != nil {
		t.Fatal(err)
	}
	x := index[listing.Rows[0].ID]
	if _, err := a.archive.Classify(ctx, x.ref, x.head, strings.Repeat("a", 32), archive.Category{Domain: "仅可读分类"}); err != nil {
		t.Fatal(err)
	}
	dir, id := a.location("sources", decide(t, a, "4").ExpectedIdentity)
	if _, err := a.AllowDirectory(ctx, DirectoryCommand{Decision: decide(t, a, "4"), Kind: "sources", ID: dir.ID}); err != nil {
		t.Fatal(err)
	}
	v := filepath.Join(root, "vault")
	if err := os.Mkdir(v, 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"合成.md": "合成正文", "图片.png": "合成附件", "credential.txt": "敏感附件", "单独.md": "api_key=合成占位"} {
		if err := os.WriteFile(filepath.Join(v, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	vault, vid := a.location("vault", decide(t, a, "5").ExpectedIdentity)
	grant, err := a.AllowDirectory(ctx, DirectoryCommand{Decision: decide(t, a, "5"), Kind: "vault", ID: vault.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.ScanDirectory(ctx, ScanCommand{Kind: "vault", ID: vault.ID, Grant: grant.ID}); err != nil {
		t.Fatal(err)
	}
	for _, area := range []string{"secrets", "run", "cache", "drafts"} {
		if _, err := a.data.SaveSnapshot(area, "X", 0, []byte(`{"example":"不要复制的私有合成占位"}`)); err != nil {
			t.Fatal(err)
		}
	}
	scope := policy.BackupScope{Target: strings.Repeat("9", 64), Vault: vid, Sources: id, History: true, Attachments: true}
	perm := backupChoice(t, a, "6", scope)
	var out bytes.Buffer
	z := newBackupZip(&out, "B"+strings.Repeat("7", 64), time.Now().UTC(), scope)
	before, err := a.collectBackup(ctx, perm, z)
	if err != nil {
		t.Fatal(err)
	}
	if err := z.finish(); err != nil {
		t.Fatal(err)
	}
	if err := a.checkBackupInputs(ctx, perm, z, before); err != nil {
		t.Fatal("未变更却丢失快照", err)
	}
	files := readBackupPackage(t, out.Bytes())
	summary := z.manifest.Summary
	if summary.Vault != 2 || summary.Sources != 2 || summary.Restricted < 1 || summary.Excluded < 2 || summary.Records < 4 {
		t.Fatal("未正确区分阅读版和私有记录缺项", summary)
	}
	if string(files["vault/合成.md"]) != "合成正文" || string(files["vault/图片.png"]) != "合成附件" || files["records/vault.json"] == nil || files["records/policy.json"] == nil || files["records/tasks/"+demo.ID+".json"] == nil || files["records/tasks/"+mixed.ID+".json"] != nil {
		t.Fatal("任务或库范围越界")
	}
	status, err := a.policy.Status()
	if err != nil {
		t.Fatal(err)
	}
	name := "records/categories/" + status.CategoryDigest(x.ref.ID) + ".json"
	if !bytes.Contains(files[name], []byte("仅可读分类")) || bytes.Contains(files["records/policy.json"], []byte("仅可读分类")) {
		t.Fatal("分类正文缺失或混入权限记录")
	}
	evidence := 0
	for name, data := range files {
		if strings.HasPrefix(name, "records/archive/") {
			evidence++
			if !bytes.Contains(data, []byte(p.Options[0].Title)) || bytes.Contains(data, []byte(p.Options[2].Title)) {
				t.Fatal("归档范围越界")
			}
		}
		if name != "manifest.json" && !strings.HasPrefix(name, "records/") && !strings.HasPrefix(name, "vault/") && !strings.HasPrefix(name, "sources/") {
			t.Fatal("非清单目录")
		}
	}
	if evidence != 1 {
		t.Fatal("混合签收不能吞掉已授权证据", evidence)
	}
	for _, forbidden := range []string{demoKey, "requestKey", "敏感附件", "合成占位", root} {
		if bytes.Contains(out.Bytes(), []byte(forbidden)) {
			t.Fatal("原始请求或未授权数据进入副本")
		}
	}
	if err := os.WriteFile(filepath.Join(v, "合成.md"), []byte("变更后正文"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.checkBackupInputs(ctx, perm, z, before); err == nil {
		t.Fatal("复制后外改仍可发布")
	}
}

func TestBackupRescanRejectsSameBytesWithDifferentIdentity(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	vault := t.TempDir()
	name := filepath.Join(vault, "合成.md")
	if err := os.WriteFile(name, []byte("原件"), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := local.OpenWorkspace(t.TempDir(), vault, "")
	if err != nil {
		t.Fatal(err)
	}
	a := New(d)
	defer closeApp(t, a)
	ctx := t.Context()
	dir, root := a.location("vault", decide(t, a, "1").ExpectedIdentity)
	if _, err := a.AllowDirectory(ctx, DirectoryCommand{Decision: decide(t, a, "1"), Kind: "vault", ID: dir.ID}); err != nil {
		t.Fatal(err)
	}
	scope := policy.BackupScope{Target: strings.Repeat("c", 64), Vault: root}
	permit := backupChoice(t, a, "2", scope)
	z := newBackupZip(io.Discard, "B"+strings.Repeat("e", 64), time.Now().UTC(), scope)
	before, err := a.collectBackup(ctx, permit, z)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	rewrite := func(text string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(name, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	rewrite("修改")
	if err := a.checkBackupInputs(ctx, permit, z, before); err == nil {
		t.Fatal("大小、时间未变的外改漏检")
	}
	rewrite("原件")
	if err := a.checkBackupInputs(ctx, permit, z, before); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(name, filepath.Join(t.TempDir(), "原件.md")); err != nil {
		t.Fatal(err)
	}
	rewrite("原件")
	if err := a.checkBackupInputs(ctx, permit, z, before); err == nil {
		t.Fatal("同字节替代原件未被发现")
	}
}
