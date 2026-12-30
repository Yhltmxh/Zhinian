package policy

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestIMECollectOnce(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	c := decision(Collect, 0, '1')
	c.Source, c.Collection = "ime", "personal"
	if KnownSource(c.Source, c.Collection) {
		t.Fatal("词表成了归档来源")
	}
	for _, bad := range []LocalCommand{
		{Action: Collect, Source: "ime", Collection: "set-1"},
		{Action: Collect, Source: "ime", Collection: "personal", Records: []string{sample}},
		{Action: Store, Source: "ime", Collection: "personal", Records: []string{sample}},
	} {
		bad.RequestKey, bad.ExpectedIdentity = c.RequestKey, identity(t, p)
		if _, _, err := p.Decide(t.Context(), bad); !errors.Is(err, ErrDenied) {
			t.Fatal("放行了不明范围", err)
		}
	}
	c.ExpectedIdentity = identity(t, p)
	r := approve(t, p, c)
	a := Access{Action: Collect, Grant: r.ID, Source: "ime", Collection: "personal"}
	allowed(t, p, Access{Action: Collect, Grant: r.ID, Source: "example", Collection: "sample"}, false)
	allowed(t, p, Access{Action: Read, Grant: r.ID, Source: a.Source, Collection: a.Collection, Record: sample}, false)
	allowed(t, p, a, true)
	if again, fresh, err := p.Decide(t.Context(), c); err != nil || fresh || again != r {
		t.Fatal("丢回执重交没有按原决定返回")
	}
	allowed(t, p, a, false)
	if _, err := p.Selection(r.ID); err != nil {
		t.Fatal(err)
	}
	revoke := approve(t, p, LocalCommand{Action: Revoke, ExpectedRevision: 1, RequestKey: strings.Repeat("2", 32), Grant: r.ID})
	if _, err := p.Selection(r.ID); !errors.Is(err, ErrDenied) {
		t.Fatal("在途接收未失效")
	}
	checkIMEBackup(t, p, 2, r.ID, revoke.ID)
}

// 只过滤词表相关决定及指向它们的撤销。不能通过丢弃全部历史来满足断言。
func checkIMEBackup(t *testing.T, p *Policy, revision uint64, excluded ...string) {
	t.Helper()
	read := decision(Read, revision, 'e')
	read.Source, read.Collection = "markdown", "vault"
	dir := approve(t, p, read)
	scope := BackupScope{Vault: sample, Target: variant, History: true}
	cmd := LocalCommand{Action: Backup, RequestKey: strings.Repeat("f", 32), ExpectedRevision: revision + 1, Backup: &scope}
	backup := approve(t, p, cmd)
	data, err := p.BackupHistory(t.Context(), BackupPermit{Scope: scope, Grant: backup.ID, RequestKey: cmd.RequestKey})
	if err != nil || !bytes.Contains(data, []byte(dir.ID)) {
		t.Fatal("缺少原有授权历史", err)
	}
	for _, key := range append(excluded, `"ime"`) {
		if bytes.Contains(data, []byte(key)) {
			t.Fatal("历史备份含词表决定或撤销引用")
		}
	}
}
