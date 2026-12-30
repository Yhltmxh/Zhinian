package policy

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestDirectoryReadIsolated(t *testing.T) {
	dir := t.TempDir()
	c := decision(Read, 0, '1')
	c.Source, c.Collection = "markdown", "vault"
	want := Access{Action: Read, Source: "markdown", Collection: "vault", Record: sample}
	t.Run("单库决定", func(t *testing.T) {
		p := accessPolicy(t, dir)
		allowed(t, p, want, false)
		if KnownSource(c.Source, c.Collection) {
			t.Fatal("库路径被当作可上传的会话来源")
		}
		c.ExpectedIdentity = identity(t, p)
		for _, mutate := range []func(*LocalCommand){
			func(c *LocalCommand) { c.Action = Store }, func(c *LocalCommand) { c.Action = Collect; c.Records = nil },
			func(c *LocalCommand) { c.Records = nil }, func(c *LocalCommand) { c.Records = []string{sample, variant} },
			func(c *LocalCommand) { c.Collection = "private" }, func(c *LocalCommand) { c.Records = []string{"vault"} }, func(c *LocalCommand) { c.Grant = "x" },
		} {
			bad := c
			mutate(&bad)
			if _, _, err := p.Decide(t.Context(), bad); !errors.Is(err, ErrDenied) {
				t.Fatal("接受了无法限定访问范围的命令", err)
			}
		}
		r := approve(t, p, c)
		want.Grant = r.ID
		allowed(t, p, want, true)
		allowed(t, p, Access{Action: Read, Source: "markdown", Collection: "sources", Record: sample}, false)
		allowed(t, p, Access{Action: Read, Source: "example", Collection: "sample", Record: sample}, false)
		other := want
		other.Record = variant
		allowed(t, p, other, false)
	})
	t.Run("重启撤销和重授", func(t *testing.T) {
		p := accessPolicy(t, dir)
		allowed(t, p, want, true)
		ctx, done, err := p.BeginScan(t.Context(), want)
		if err != nil {
			t.Fatal(err)
		}
		defer done()
		if _, fresh, err := p.Decide(t.Context(), c); err != nil || fresh || ctx.Err() != nil {
			t.Fatal("原键重交中断已获准扫描", err)
		}
		revoke := LocalCommand{Action: Revoke, ExpectedRevision: 1, RequestKey: strings.Repeat("2", 32), Grant: want.Grant}
		approve(t, p, revoke)
		if !errors.Is(ctx.Err(), context.Canceled) {
			t.Error("撤销后仍在枚举")
		}
		allowed(t, p, want, false)
		c.ExpectedRevision, c.RequestKey = 2, strings.Repeat("3", 32)
		r := approve(t, p, c)
		allowed(t, p, want, false)
		want.Grant = r.ID
		allowed(t, p, want, true)
		status, err := p.Status()
		if err != nil || len(status.Grants) != 1 || status.ReadGrant("markdown", "vault", sample) != r.ID {
			t.Fatal("授权清单未准确显示当前决定", err)
		}
	})
}

func TestScanRequiresDirectoryAndGrant(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	r := approve(t, p, decision(Read, 0, '1'))
	for _, check := range []Access{
		{Action: Read, Source: "example", Collection: "sample", Record: sample, Grant: r.ID},
		{Action: Read, Source: "markdown", Collection: "sources", Record: sample, Grant: r.ID},
	} {
		if ctx, release, err := p.BeginScan(t.Context(), check); !errors.Is(err, ErrDenied) || ctx != nil || release != nil {
			t.Fatal("签发了不合范围的扫描", err)
		}
	}
	c := decision(Read, 1, '2')
	c.Source, c.Collection = "markdown", "sources"
	r = approve(t, p, c)
	want := Access{Action: Read, Source: c.Source, Collection: c.Collection, Record: sample}
	if _, _, err := p.BeginScan(t.Context(), want); !errors.Is(err, ErrDenied) {
		t.Fatal("未固定扫描许可")
	}
	want.Grant = r.ID
	ctx, end, err := p.BeginScan(t.Context(), want)
	if err != nil {
		t.Fatal(err)
	}
	end()
	if ctx.Err() == nil {
		t.Fatal("扫描结束后仍保留上下文")
	}
}
