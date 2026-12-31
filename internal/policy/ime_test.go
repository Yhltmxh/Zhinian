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

func TestIMEVersionRights(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	collect := decision(Collect, 0, '1')
	collect.Source, collect.Collection = "ime", "personal"
	once := approve(t, p, collect)
	c := decision(Store, 1, '2')
	c.ExpectedIdentity = identity(t, p)
	c.Source, c.Collection, c.Intake, c.IMEVersion = "ime", "personal", once.ID, 1
	deny := func(cmd LocalCommand) {
		t.Helper()
		if _, _, err := p.Decide(t.Context(), cmd); !errors.Is(err, ErrDenied) {
			t.Fatal("接受不完整或跨用途决定", err)
		}
	}
	deny(c)
	allowed(t, p, Access{Action: Collect, Grant: once.ID, Source: "ime", Collection: "personal"}, true)
	for _, change := range []func(*LocalCommand){
		func(c *LocalCommand) { c.IMEVersion = 0 },
		func(c *LocalCommand) { c.Records = []string{sample, variant} },
		func(c *LocalCommand) { c.Intake = "" },
		func(c *LocalCommand) { c.Intake = ""; c.Source = "example"; c.Collection = "sample" },
		func(c *LocalCommand) { c.Intake = ""; c.Action = Read },
	} {
		bad := c
		change(&bad)
		deny(bad)
	}
	save := approve(t, p, c)
	s, err := p.Status()
	if err != nil || !s.RecordedIME(save.ID, c) || s.Grants[0].IMEVersion != 1 || s.ReadGrant("ime", "personal", sample) != "" {
		t.Fatal("保存未核账或附带阅读")
	}
	lock, err := p.AcquireStore(t.Context(), save.ID, c)
	if err != nil {
		t.Fatal(err)
	}
	lock()
	// 不允许通用 Acquire 绕过冻结的整份选择和接收复核。
	allowed(t, p, Access{Action: Store, Grant: save.ID, Source: "ime", Collection: "personal", Record: sample}, false)
	r := decision(Read, 2, '3')
	r.Source, r.Collection, r.IMEVersion, r.ExpectedIdentity = "ime", "personal", 1, identity(t, p)
	bad := r
	bad.IMEVersion = 2
	deny(bad)
	bad = r
	bad.Records = []string{variant}
	deny(bad)
	read := approve(t, p, r)
	if lock, err := p.AcquireStore(t.Context(), save.ID, c); lock != nil || !errors.Is(err, ErrDenied) {
		t.Fatal("决定修订推进后仍可持旧许可写入")
	}
	want := Access{Action: Read, Source: "ime", Collection: "personal", Record: sample}
	allowed(t, p, want, false)
	want.Grant = read.ID
	allowed(t, p, want, true)
	revoke := func(id, key string, n uint64) Receipt {
		return approve(t, p, LocalCommand{Action: Revoke, Grant: id, RequestKey: strings.Repeat(key, 32), ExpectedRevision: n})
	}
	r1 := revoke(save.ID, "4", 3)
	allowed(t, p, want, true)
	r2 := revoke(read.ID, "5", 4)
	allowed(t, p, want, false)
	s, err = p.Status()
	if err != nil || !s.RecordedIME(save.ID, c) || s.RecordedIME(read.ID, c) {
		t.Fatal("撤权改变了核账依据")
	}
	checkIMEBackup(t, p, 5, save.ID, read.ID, once.ID, r1.ID, r2.ID)
}

// 只过滤不属于旧备份的决定及指向它们的撤销。不能通过丢弃全部历史来满足断言。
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
			t.Fatal("历史备份含会话、词表决定或撤销引用")
		}
	}
}
