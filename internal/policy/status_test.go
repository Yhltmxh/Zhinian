package policy

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestStatusAndExpiry(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	now := time.Now()
	p.now = func() time.Time { return now }
	first := approve(t, p, decision(Collect, 0, '1'))
	if _, err := p.Selection(first.ID); !errors.Is(err, ErrDenied) {
		t.Fatal("未接收即存在清单")
	}
	allowed(t, p, Access{Action: Collect, Source: "example", Collection: "sample", Grant: first.ID}, true)
	until, err := p.Selection(first.ID)
	if err != nil || !until.Equal(now.Add(15*time.Minute)) {
		t.Fatal("没有可用的临时选择期", err)
	}
	save := approve(t, p, decision(Store, 1, '2'))
	read := decision(Read, 2, '3')
	read.Records = append(read.Records, variant)
	older := approve(t, p, read)
	latest := approve(t, p, decision(Read, 3, '4'))
	status, err := p.Status()
	if err != nil || status.Head.Revision != 4 || len(status.Grants) != 4 || status.Grants[0].ID != latest.ID ||
		status.Grants[1].Count != 1 || status.Grants[1].ID != older.ID || status.Grants[2].ID != save.ID || status.Grants[3].ID != first.ID {
		t.Fatal("未按用途和最新阅读范围展示许可", err)
	}
	if status.ReadGrant("example", "sample", variant) != older.ID || status.ReadGrant("example", "sample", sample) != latest.ID || status.ReadGrant("example", "other", sample) != "" {
		t.Fatal("有效范围未按来源和版本区分")
	}
	b, err := json.Marshal(status)
	if err != nil || bytes.Contains(b, []byte(read.RequestKey)) || bytes.Contains(b, []byte(sample)) {
		t.Fatal("清单暴露决定键或原文指纹")
	}
	approve(t, p, LocalCommand{RequestKey: strings.Repeat("5", 32), ExpectedRevision: 4, Action: Revoke, Grant: latest.ID})
	now = until
	if _, err := p.Selection(first.ID); !errors.Is(err, ErrDenied) {
		t.Fatal("接收窗口过期后仍被使用")
	}
	status, err = p.Status()
	if err != nil || status.ReadGrant("example", "sample", sample) != "" || len(status.Grants) != 2 || status.Grants[0].Count != 1 || status.Grants[0].ID != older.ID {
		t.Fatal("撤销恢复了旧范围或过期许可", err)
	}
}

func TestSelectionChecksRevocationAndRestart(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	r := approve(t, p, decision(Collect, 0, '1'))
	allowed(t, p, Access{Action: Collect, Source: "example", Collection: "sample", Grant: r.ID}, true)
	if _, err := New(p.data).Selection(r.ID); !errors.Is(err, ErrDenied) {
		t.Fatal("通过落盘记录重建临时接收")
	}
	if _, err := p.Selection(r.ID); err != nil {
		t.Fatal(err)
	}
	approve(t, p, LocalCommand{RequestKey: strings.Repeat("2", 32), ExpectedRevision: 1, Action: Revoke, Grant: r.ID})
	if _, err := p.Selection(r.ID); !errors.Is(err, ErrDenied) {
		t.Fatal("撤销后仍可使用临时选择")
	}
}

func TestAcquireStoreMatchesEntireDecision(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	c := decision(Store, 0, '1')
	c.ExpectedIdentity = identity(t, p)
	c.Records = append(c.Records, variant)
	r := approve(t, p, c)
	check := func(cmd LocalCommand, grant string, ok bool) {
		t.Helper()
		unlock, err := p.AcquireStore(t.Context(), grant, cmd)
		if unlock != nil {
			unlock()
		}
		if ok && (err != nil || unlock == nil) || !ok && (unlock != nil || !errors.Is(err, ErrDenied)) {
			t.Fatal("整批签收条件与决定不一致", ok, err)
		}
	}
	check(c, r.ID, true)
	check(c, "other", false)
	bad := c
	bad.Records = []string{sample}
	check(bad, r.ID, false)
	bad.Records = []string{variant, sample}
	check(bad, r.ID, false)
	approve(t, p, LocalCommand{RequestKey: strings.Repeat("2", 32), ExpectedRevision: 1, Action: Revoke, Grant: r.ID})
	check(c, r.ID, false)
}

func TestIntakeMustBeLiveAndSingleUse(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	input := approve(t, p, decision(Collect, 0, '1'))
	c := decision(Store, 1, '2')
	c.ExpectedIdentity = identity(t, p)
	c.Intake = input.ID
	if _, _, err := p.Decide(t.Context(), c); !errors.Is(err, ErrDenied) {
		t.Fatal("未接收输入就允许永久保存")
	}
	allowed(t, p, Access{Action: Collect, Source: "example", Collection: "sample", Grant: input.ID}, true)
	r := approve(t, p, c)
	next := decision(Store, 2, '3')
	next.ExpectedIdentity = c.ExpectedIdentity
	next.Intake = input.ID
	if _, _, err := p.Decide(t.Context(), next); !errors.Is(err, ErrDenied) {
		t.Fatal("同一次预检签收了另一项决定")
	}
	p.EndSelection(input.ID)
	if release, err := p.AcquireStore(t.Context(), r.ID, c); release != nil || !errors.Is(err, ErrDenied) {
		t.Fatal("窗口释放后能再次接单")
	}
	allowed(t, p, Access{Action: Store, Source: "example", Collection: "sample", Record: sample, Grant: r.ID}, true)
}
