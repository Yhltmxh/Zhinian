package library

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func TestBackupSeparatesVaultAndHistory(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	putNote(t, dir, "合成.md", "不会存在保护记录的正文")
	putNote(t, dir, "附件.txt", "附件另选")
	l, id := openNotes(t, t.TempDir(), dir)
	read := allowNotes(t, l, id, "1")
	if _, err := l.Scan(ctx, read, "", nil); err != nil {
		t.Fatal(err)
	}
	permit := policy.BackupPermit{Grant: read, Scope: policy.BackupScope{Target: strings.Repeat("a", 64), Vault: id}}
	if _, err := l.BackupFiles(ctx, permit); !errors.Is(err, policy.ErrDenied) {
		t.Fatal("阅读等同备份", err)
	}
	for _, extra := range []bool{false, true} {
		h, err := l.policy.Head()
		if err != nil {
			t.Fatal(err)
		}
		permit.Scope.History, permit.Scope.Attachments = extra, extra
		key := "2"
		if extra {
			key = "3"
		}
		permit.RequestKey = strings.Repeat(key, 32)
		r, _, err := l.policy.Decide(ctx, policy.LocalCommand{RequestKey: permit.RequestKey, Action: policy.Backup, Backup: &permit.Scope, ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision})
		if err != nil {
			t.Fatal(err)
		}
		permit.Grant = r.ID
		files, err := l.BackupFiles(ctx, permit)
		if err != nil || len(files.Files) != 1 && !extra || extra && len(files.Files) != 2 {
			t.Fatal("主库选择丢失", err)
		}
		data, err := l.BackupProtection(ctx, permit)
		if extra {
			if err != nil || !bytes.Contains(data, []byte("合成.md")) || bytes.Contains(data, []byte("正文")) {
				t.Fatal("保护记录不完整或夹带正文", err)
			}
		} else if data != nil || !errors.Is(err, policy.ErrDenied) {
			t.Fatal("未选择仍能取得历史", err)
		}
	}
}

func TestBackupRejectsSensitivePreviousPath(t *testing.T) {
	dir := t.TempDir()
	name := putNote(t, dir, "API_KEY=合成.md", "正文")
	l, id := openNotes(t, t.TempDir(), dir)
	read := allowNotes(t, l, id, "1")
	ctx := t.Context()
	if _, err := l.Scan(ctx, read, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(name, filepath.Join(dir, "正常.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Scan(ctx, read, "", nil); err != nil {
		t.Fatal(err)
	}
	h, err := l.policy.Head()
	if err != nil {
		t.Fatal(err)
	}
	p := policy.BackupPermit{Scope: policy.BackupScope{Vault: id, Target: strings.Repeat("b", 64), History: true}, RequestKey: strings.Repeat("3", 32)}
	r, _, err := l.policy.Decide(ctx, policy.LocalCommand{Action: policy.Backup, RequestKey: p.RequestKey, ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, Backup: &p.Scope})
	if err != nil {
		t.Fatal(err)
	}
	p.Grant = r.ID
	if list, err := l.BackupFiles(ctx, p); err != nil || len(list.Files) != 1 {
		t.Fatal("影响当前普通文件", err)
	}
	if raw, err := l.BackupProtection(ctx, p); raw != nil || !errors.Is(err, local.ErrBackupExcluded) {
		t.Fatal("旧名泄漏到历史记录", err)
	}
}
