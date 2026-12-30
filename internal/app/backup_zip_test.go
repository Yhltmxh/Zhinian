package app

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func TestBackupZipMatchesManifestAndRejectsPartialTransfer(t *testing.T) {
	var out bytes.Buffer
	operation := "B" + strings.Repeat("2", 64)
	scope := policy.BackupScope{Target: strings.Repeat("7", 64), Vault: strings.Repeat("e", 64), History: true}
	cutoff := time.Now().UTC()
	z := newBackupZip(&out, operation, cutoff, scope)
	z.manifest.Summary.Unverified = 1
	raw := []byte("# 主库原样\r\n")
	name := "vault/笔记/合成.md"
	if err := z.add(name, "file", raw); err != nil {
		t.Fatal(err)
	}
	if err := z.add("records/policy.json", "policy-v1", []byte("[]")); err != nil {
		t.Fatal(err)
	}
	if err := z.finish(); err != nil {
		t.Fatal(err)
	}
	if z.add("vault/另一个.md", "file", raw) == nil || z.finish() == nil {
		t.Fatal("封存后又写入")
	}
	size := int64(out.Len())
	ctx := t.Context()
	if err := z.verify(ctx, bytes.NewReader(out.Bytes()), size); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(out.Bytes()), size)
	if err != nil || len(archive.File) != 3 || archive.File[0].Name != name || archive.File[2].Name != "manifest.json" {
		t.Fatal("不是独立可读的相对路径清单", err)
	}
	m, err := archive.Open("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest backupManifest
	if err := errors.Join(json.UnmarshalRead(m, &manifest, json.RejectUnknownMembers(true)), m.Close()); err != nil {
		t.Fatal(err)
	}
	if manifest.Schema != 1 || manifest.Scope != scope || manifest.Operation != operation || manifest.Recovery != "unverified" || !manifest.Cutoff.Equal(cutoff) ||
		len(manifest.Members) != 2 || manifest.Members[0] != (backupMember{name, "file", int64(len(raw)), checksum(raw)}) ||
		manifest.Summary != (BackupSummary{Vault: 1, Records: 1, Bytes: int64(len(raw) + 2), Unverified: 1}) {
		t.Fatal("副本清单未反映实际文件和缺项")
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if err := z.verify(stopped, bytes.NewReader(out.Bytes()), size); !errors.Is(err, context.Canceled) {
		t.Fatal("撤销后仍验成")
	}
	for _, entry := range archive.File {
		offset, err := entry.DataOffset()
		if err != nil {
			t.Fatal(err)
		}
		corrupted := slices.Clone(out.Bytes())
		corrupted[offset] ^= 1
		if z.verify(ctx, bytes.NewReader(corrupted), size) == nil {
			t.Fatal("没有发现内容或清单被改动")
		}
	}
	if z.verify(ctx, bytes.NewReader(out.Bytes()), size-10) == nil {
		t.Fatal("截断的包仍算成功")
	}
	z.manifest.Members[0].SHA256 = checksum([]byte("同一个压缩包，核对别的清单"))
	if z.verify(ctx, bytes.NewReader(out.Bytes()), size) == nil {
		t.Fatal("校验只信压缩包自身")
	}
}

type fullBackupDisk struct{}

func (fullBackupDisk) Write(b []byte) (int, error) { return len(b) / 2, io.ErrShortWrite }

func TestBackupZipNeverWritesArbitraryOrDuplicatePaths(t *testing.T) {
	scope := policy.BackupScope{Vault: strings.Repeat("1", 64)}
	for _, name := range []string{"vault/../escape", "vault/a/./B.md", "vault/a/", "/absolute", "D:/path", "vault/a\\b.md", "manifest.json", "private/settings", "records/policy.json", "sources/a.md", "vault/.obsidian/config.md", "vault/CON.md", "vault/A.MD", "vault/pic.png"} {
		z := newBackupZip(io.Discard, "B"+strings.Repeat("b", 64), time.Now().UTC(), scope)
		if err := z.add("vault/a.md", "file", []byte("ok")); err != nil {
			t.Fatal(err)
		}
		if err := z.add(name, "file", []byte("bad")); err == nil {
			t.Fatal("越界、重名或未选择", name)
		}
		if z.finish() == nil {
			t.Fatal("错误后仍允许封存")
		}
	}
	z := newBackupZip(fullBackupDisk{}, "B"+strings.Repeat("a", 64), time.Now().UTC(), scope)
	if err := z.add("vault/a.md", "file", []byte("ok")); err != nil {
		t.Fatal(err)
	}
	if err := z.finish(); !errors.Is(err, io.ErrShortWrite) {
		t.Fatal("未发现缓冲刷写错误", err)
	}
}
