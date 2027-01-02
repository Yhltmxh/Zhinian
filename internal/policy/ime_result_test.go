package policy

import (
	"errors"
	"strings"
	"testing"
)

func TestIMEResultRights(t *testing.T) {
	for _, kind := range []string{"local", "sample"} {
		t.Run(kind, func(t *testing.T) {
			p := accessPolicy(t, t.TempDir())
			ctx := t.Context()
			save := decision(Store, 0, '1')
			save.WordInput = variant
			save.ExpectedIdentity, save.Source, save.Collection = identity(t, p), "ime-result", kind
			refuse := func(c LocalCommand) {
				t.Helper()
				if _, _, err := p.Decide(ctx, c); !errors.Is(err, ErrDenied) {
					t.Fatal("建议越权", err)
				}
			}
			for _, edit := range []func(*LocalCommand){
				func(c *LocalCommand) { c.Action = Read },
				func(c *LocalCommand) { c.WordInput = "" },
				func(c *LocalCommand) { c.Action = Collect; c.Records = nil },
				func(c *LocalCommand) { c.Collection = "personal" },
				func(c *LocalCommand) { c.Records = []string{sample, variant} },
				func(c *LocalCommand) { c.Intake = "G" + variant },
				func(c *LocalCommand) { c.IMEVersion = 1 },
				func(c *LocalCommand) { c.IMEOrigins = variant },
			} {
				c := save
				edit(&c)
				refuse(c)
			}
			store := approve(t, p, save)
			want := Access{Action: Read, Source: save.Source, Collection: kind, Record: sample, Grant: store.ID}
			allowed(t, p, want, false)
			denyStore := want
			denyStore.Action = Store
			allowed(t, p, denyStore, false)
			unlock, err := p.AcquireStore(ctx, store.ID, save)
			if err != nil {
				t.Fatal("缺本次结果保存权", err)
			}
			unlock()
			cmd := save
			cmd.Action, cmd.ExpectedRevision, cmd.RequestKey = Read, 1, strings.Repeat("2", 32)
			wrong := cmd
			wrong.Records = []string{variant}
			refuse(wrong)
			read := approve(t, p, cmd)
			if release, err := p.AcquireStore(ctx, store.ID, save); err == nil {
				release()
				t.Fatal("沿用旧保存决定")
			}
			want.Grant = read.ID
			allowed(t, p, want, true)
			empty := want
			empty.Grant = ""
			allowed(t, p, empty, false)
			revoke := approve(t, p, LocalCommand{Action: Revoke, ExpectedRevision: 2, RequestKey: strings.Repeat("3", 32), Grant: read.ID})
			allowed(t, p, want, false)
			checkIMEBackup(t, p, 3, store.ID, read.ID, revoke.ID, "ime-result")
		})
	}
}
