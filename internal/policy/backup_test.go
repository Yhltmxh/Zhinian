package policy

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func TestManualBackupNeedsExactChoiceAndActiveReads(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	ctx := t.Context()
	read := decision(Read, 0, '1')
	read.Source, read.Collection = "markdown", "vault"
	before := approve(t, p, read)
	scope := BackupScope{Target: variant, Vault: sample, History: true}
	c := LocalCommand{Action: Backup, ExpectedIdentity: identity(t, p), ExpectedRevision: 1, RequestKey: strings.Repeat("2", 32), Backup: &scope}
	for _, change := range []func(*LocalCommand){
		func(c *LocalCommand) { c.Backup = nil },
		func(c *LocalCommand) { c.Source = "markdown" },
		func(c *LocalCommand) { c.Grant = before.ID },
		func(c *LocalCommand) { c.Records = []string{sample} },
		func(c *LocalCommand) { c.Backup.Sources = sample },
		func(c *LocalCommand) { c.Backup.Sources = strings.Repeat("c", 64) },
		func(c *LocalCommand) { c.Backup.Target = sample },
		func(c *LocalCommand) { c.Backup.Target = "directory" },
		func(c *LocalCommand) { c.Backup.Vault = "" },
		func(c *LocalCommand) {
			c.Action = Read
			c.Source = "markdown"
			c.Collection = "vault"
			c.Records = []string{sample}
		},
	} {
		bad, option := c, scope
		bad.Backup = &option
		change(&bad)
		if _, _, err := p.Decide(ctx, bad); !errors.Is(err, ErrDenied) {
			t.Fatal("给出范围不明或操作混用的许可", err)
		}
	}
	want := BackupPermit{Scope: scope, Grant: before.ID, RequestKey: c.RequestKey}
	deny := func(w BackupPermit) {
		t.Helper()
		if unlock, err := p.AcquireBackup(ctx, w); unlock != nil || !errors.Is(err, ErrDenied) {
			t.Fatal("意外获准备份", err)
		}
		if b, err := p.BackupHistory(ctx, w); b != nil || !errors.Is(err, ErrDenied) {
			t.Fatal("意外获得授权记录", err)
		}
	}
	deny(want)
	grant := approve(t, p, c)
	want.Grant = grant.ID
	for _, change := range []func(*BackupPermit){
		func(w *BackupPermit) { w.Scope.Target = sample },
		func(w *BackupPermit) { w.Scope.History = false },
		func(w *BackupPermit) { w.Scope.Attachments = true },
		func(w *BackupPermit) { w.Scope.Sources = sample },
		func(w *BackupPermit) { w.Grant = before.ID },
		func(w *BackupPermit) { w.Grant = "" },
		func(w *BackupPermit) { w.RequestKey = read.RequestKey },
	} {
		bad := want
		change(&bad)
		deny(bad)
	}
	allowed(t, p, Access{Action: Backup, Grant: grant.ID}, false)
	status, err := p.Status()
	if err != nil || len(status.Grants) != 1 || status.Grants[0].ID != before.ID {
		t.Fatal("混入持久许可", err)
	}
	unlock, err := p.AcquireBackup(ctx, want)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	scan, done, err := p.BeginBackup(ctx, want)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if _, fresh, err := p.Decide(ctx, c); err != nil || fresh || scan.Err() != nil {
		t.Fatal("重交失去原许可", err)
	}
	data, err := p.BackupHistory(ctx, want)
	if err != nil || !bytes.Contains(data, []byte(grant.ID)) || bytes.Contains(data, []byte(c.RequestKey)) || bytes.Contains(data, []byte("requestKey")) {
		t.Fatal("授权历史缺失或含请求键", err)
	}
	approve(t, p, LocalCommand{Action: Revoke, Grant: before.ID, RequestKey: strings.Repeat("3", 32), ExpectedRevision: 2})
	if scan.Err() == nil {
		t.Fatal("撤销读权后仍在复制")
	}
	deny(want)
	read.ExpectedRevision, read.RequestKey = 3, strings.Repeat("4", 32)
	approve(t, p, read)
	deny(want)
}

func TestManualBackupWithoutHistoryAndRevocation(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	read := decision(Read, 0, '1')
	read.Source, read.Collection = "markdown", "sources"
	approve(t, p, read)
	scope := BackupScope{Sources: sample, Target: variant, Attachments: true}
	c := LocalCommand{Action: Backup, ExpectedRevision: 1, RequestKey: strings.Repeat("2", 32), Backup: &scope}
	grant := approve(t, p, c)
	want := BackupPermit{Scope: scope, Grant: grant.ID, RequestKey: c.RequestKey}
	if history, err := p.BackupHistory(t.Context(), want); history != nil || !errors.Is(err, ErrDenied) {
		t.Fatal("未选择授权历史仍可复制", err)
	}
	ctx, done, err := p.BeginBackup(t.Context(), want)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	approve(t, p, LocalCommand{Action: Revoke, Grant: grant.ID, ExpectedRevision: 2, RequestKey: strings.Repeat("3", 32)})
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("单次许可撤销没有中断复制")
	}
	if unlock, err := p.AcquireBackup(t.Context(), want); unlock != nil || !errors.Is(err, ErrDenied) {
		t.Fatal("撤销后仍允许发布", err)
	}
}

func TestChatEvidenceDoesNotEnterLegacyBackup(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	session := strings.Repeat("5", 64)
	var excluded []string
	for i, action := range []Action{Store, Read, Collect} {
		grant := approve(t, p, LocalCommand{Action: action, Source: "chat", Collection: "offline", Records: []string{session}, ExpectedRevision: uint64(i), RequestKey: strings.Repeat([]string{"1", "2", "3"}[i], 32)})
		excluded = append(excluded, grant.ID)
	}
	revoked := approve(t, p, LocalCommand{Action: Revoke, Grant: excluded[1], RequestKey: strings.Repeat("4", 32), ExpectedRevision: 3})
	checkIMEBackup(t, p, 4, append(excluded, revoked.ID, session, `"chat"`)...)
}
