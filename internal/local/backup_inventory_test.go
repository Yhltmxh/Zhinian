package local

import (
	"encoding/pem"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestBackupListCoversOnlyChosenFiles(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	for _, name := range []string{"文档.MD", "文档/图.png", "资料/记录.txt", "资料/附件.pdf", "秘密.key", "凭证.TXT", "private/run/ticket.md", "cache/old.md", "tokens.txt", "secrets/a.png", "a.log", "旧备份.zip", "credentials.json", ".obsidian/config.md", ".env"} {
		addFile(t, dir, name, []byte(name))
	}
	tooBig := addFile(t, dir, "大.md", nil)
	if err := os.Truncate(tooBig, SnapshotLimit+1); err != nil {
		t.Fatal(err)
	}
	v := scanVault(t, dir)
	list, err := v.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, extra := range []bool{true, false} {
		selected := list.ForBackup(extra)
		want := 1
		if extra {
			want = 4
		}
		if len(selected.Files) != want || selected.Oversize != 1 || selected.Skipped != 2 || selected.Unselected != 4-want || selected.Excluded != 9 {
			t.Fatal("未按范围排除目录、凭据和未选择的附件", len(selected.Files), selected.Oversize, selected.Skipped, selected.Unselected, selected.Excluded)
		}
		for _, entry := range selected.Files {
			name := entry.Path()
			if name != "文档.MD" && (!extra || name != "文档/图.png" && name != "资料/记录.txt" && name != "资料/附件.pdf") {
				t.Fatal("越界")
			}
			raw, base, err := entry.Read(ctx)
			if err != nil || string(raw) != name || base.Digest != digest(raw) {
				t.Fatal("未取得原始文件", err)
			}
		}
	}
}

func TestBackupEntryRejectsChangedOrSensitiveFile(t *testing.T) {
	dir := t.TempDir()
	v := scanVault(t, dir)
	ctx := t.Context()
	fakeBlock := func(kind string) string {
		return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: []byte("合成样本")}))
	}
	for _, data := range []string{fakeBlock("PRIVATE KEY"), fakeBlock("OPENSSH PRIVATE KEY"), fakeBlock("PGP PRIVATE KEY BLOCK"), "API_KEY = synthetic", "a\x00b", "\xff"} {
		name := addFile(t, dir, "资料.md", []byte(data))
		inv, err := v.Inventory(ctx)
		if err != nil {
			t.Fatal(err)
		}
		set := inv.ForBackup(true)
		if len(set.Files) != 1 {
			t.Fatal("未列出待核文件")
		}
		entry := set.Files[0]
		if raw, _, err := entry.Read(ctx); raw != nil || !errors.Is(err, ErrBackupExcluded) {
			t.Fatal("放过凭据标记或无效 Markdown", err)
		}
		if err := os.WriteFile(name, []byte(strings.Repeat("a", len(data)+1)), 0600); err != nil {
			t.Fatal(err)
		}
		if raw, _, err := entry.Read(ctx); err == nil || errors.Is(err, ErrBackupExcluded) || raw != nil {
			t.Fatal("把外改当作可忽略项", err)
		}
	}
}

func TestBackupRejectsCredentialNamesAndFields(t *testing.T) {
	for _, name := range []string{"ACCESS_TOKEN.txt", "文件/client_secret.txt", "Authorization.md", "refresh-token.txt", "API_KEY=合成样本.md", "凭据.txt"} {
		if backupKind(name) != "" {
			t.Fatal("敏感文件名进入清单")
		}
	}
	for _, data := range []string{"\"api_key\"\n : \"合成\"", "TOKEN=合成", "密码：合成", "凭据=测试", "credential = 测试", "密钥 = 合成"} {
		if !BackupExcluded([]byte(data)) {
			t.Fatal("凭据字段未排除")
		}
	}
}
