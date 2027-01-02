package policy

import (
	"errors"
	"strings"
	"testing"
)

func TestIMENoteRights(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	read := decision(Read, 0, '1')
	read.Source, read.Collection = "markdown", "vault"
	dir := approve(t, p, read)
	field := decision(Read, 1, '2')
	field.Source, field.Collection, field.Records, field.ExpectedIdentity = "ime-note", "tag", []string{variant}, identity(t, p)
	want := Access{Action: Read, Source: field.Source, Collection: "tag", Record: variant, Grant: dir.ID}
	allowed(t, p, want, false)
	for _, edit := range []func(*LocalCommand){
		func(c *LocalCommand) { c.Collection = "body" },
		func(c *LocalCommand) { c.Action = Store },
		func(c *LocalCommand) { c.Records = []string{variant, sample} },
		func(c *LocalCommand) { c.Records = nil },
	} {
		bad := field
		edit(&bad)
		if _, _, err := p.Decide(t.Context(), bad); !errors.Is(err, ErrDenied) {
			t.Fatal("字段授权范围错误", err)
		}
	}
	use := approve(t, p, field)
	want.Grant = use.ID
	allowed(t, p, want, true)
	for _, edit := range []func(*Access){
		func(a *Access) { a.Record = sample },
		func(a *Access) { a.Collection = "title" },
		func(a *Access) { a.Grant = "" },
		func(a *Access) { a.Source = "markdown"; a.Collection = "vault"; a.Record = sample },
	} {
		bad := want
		edit(&bad)
		allowed(t, p, bad, false)
	}
	revoked := approve(t, p, LocalCommand{Action: Revoke, ExpectedRevision: 2, RequestKey: strings.Repeat("3", 32), Grant: use.ID})
	allowed(t, p, want, false)
	if r, fresh, err := p.Decide(t.Context(), field); err != nil || fresh || !r.Revoked {
		t.Fatal("重交复活了撤销的用途")
	}
	checkIMEBackup(t, p, 3, use.ID, revoked.ID, "ime-note", `"records":["`+variant+`"]`)
}
