package policy

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

func imeApproval(t *testing.T, p *Policy) LocalCommand {
	t.Helper()
	collect := decision(Collect, 0, '1')
	collect.Source, collect.Collection = "ime", "personal"
	once := approve(t, p, collect)
	allowed(t, p, Access{Grant: once.ID, Action: Collect, Source: "ime", Collection: "personal"}, true)
	store := decision(Store, 1, '2')
	store.Source, store.Collection, store.IMEVersion, store.Intake = "ime", "personal", 1, once.ID
	approve(t, p, store)
	read := decision(Read, 2, '3')
	read.Source, read.Collection, read.IMEVersion = "ime", "personal", 1
	grant := approve(t, p, read)
	site := local.IMESite{Exact: strings.Repeat("7", 64), Trail: []local.IMEPoint{
		{Directory: variant, Position: strings.Repeat("c", 64)},
		{Directory: strings.Repeat("d", 64), Position: strings.Repeat("e", 64)},
	}}
	c := decision(Export, 3, '4')
	c.Source, c.Collection, c.IMEVersion, c.ExpectedIdentity = "ime", "personal", 1, identity(t, p)
	c.Export = &IMEExportScope{Target: site, Request: strings.Repeat("f", 64), Read: grant.ID}
	return c
}

func TestIMEExportRights(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	c := imeApproval(t, p)
	ctx := t.Context()
	deny := func(candidate LocalCommand) {
		t.Helper()
		if _, _, err := p.Decide(ctx, candidate); !errors.Is(err, ErrDenied) {
			t.Fatal("放过无效词表导出许可", err)
		}
	}
	for _, change := range []func(*LocalCommand){
		func(b *LocalCommand) { b.Export = nil },
		func(b *LocalCommand) { b.Export.Target = local.IMESite{} },
		func(b *LocalCommand) { b.Export.Request = "" },
		func(b *LocalCommand) { b.Export.Read = "G" + sample },
		func(b *LocalCommand) { b.Export.Last = IMEReading{Record: variant, Read: c.Export.Read} },
		func(b *LocalCommand) { b.Export.Baseline = IMEReading{Record: sample, Read: "G" + sample} },
		func(b *LocalCommand) { b.Export.Last = IMEReading{Read: c.Export.Read} },
		func(b *LocalCommand) { b.IMEVersion = 2 },
		func(b *LocalCommand) { b.Action = Read },
		func(b *LocalCommand) { b.Action = Store },
		func(b *LocalCommand) { b.Grant = c.Export.Read },
		func(b *LocalCommand) { b.Records = []string{sample, variant} },
		func(b *LocalCommand) { b.Records = []string{variant} },
		func(b *LocalCommand) { b.Source = "example"; b.Collection = "sample" },
		func(b *LocalCommand) { b.Backup = &BackupScope{} },
	} {
		bad, scope := c, *c.Export
		bad.Export = &scope
		change(&bad)
		deny(bad)
	}
	r := approve(t, p, c)
	s, e := p.Status()
	if e != nil || len(s.Grants) == 0 || s.Grants[0].ID != r.ID || s.Grants[0].Action != Export || s.Grants[0].IMEVersion != 1 {
		t.Fatal("无法在许可清单找到本次导出", e)
	}
	if again, fresh, err := p.Decide(ctx, c); err != nil || fresh || again != r {
		t.Fatal("同一命令重复签发", err)
	}
	wrong, scope := c, *c.Export
	wrong.Export = &scope
	wrong.Export.Request = variant
	if _, _, err := p.Decide(ctx, wrong); !errors.Is(err, ErrConflict) {
		t.Fatal("同键换输入未受阻", err)
	}
	for _, cmd := range []LocalCommand{wrong, {}, decision(Read, 2, '3')} {
		if release, err := p.AcquireIMEExport(ctx, r.ID, cmd); release != nil || !errors.Is(err, ErrDenied) {
			t.Fatal("未冻结原范围", err)
		}
	}
	allowed(t, p, Access{Action: Export, Source: "ime", Collection: "personal", Grant: r.ID, Record: sample}, false)
	allowed(t, p, Access{Action: Read, Source: "ime", Collection: "personal", Grant: r.ID, Record: sample}, false)
	if release, err := p.AcquireIMEExport(ctx, c.Export.Read, c); release != nil || !errors.Is(err, ErrDenied) {
		t.Fatal("凭读权即可写盘")
	}
	unlock, err := p.AcquireIMEExport(ctx, r.ID, c)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	work, done, err := p.BeginIMEExport(ctx, r.ID, c)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	revoke := approve(t, p, LocalCommand{Action: Revoke, ExpectedRevision: 4, RequestKey: strings.Repeat("5", 32), Grant: r.ID})
	if work.Err() == nil {
		t.Fatal("撤销未停止在途暂存")
	}
	if release, err := p.AcquireIMEExport(ctx, r.ID, c); release != nil || !errors.Is(err, ErrDenied) {
		t.Fatal("撤销后仍能发布")
	}
	allowed(t, p, Access{Action: Read, Source: "ime", Collection: "personal", Grant: c.Export.Read, Record: sample}, true)
	status, err := p.Status()
	if err != nil {
		t.Fatal(err)
	}
	history := status.IMEExports()
	if len(history) != 1 || !history[0].Revoked || !history[0].Matches(c) || history[0].Matches(wrong) || history[0].Grant != r.ID || history[0].Target.ID() != c.Export.Target.ID() {
		t.Fatal("撤销后历史签收范围消失或可串用")
	}
	history[0].Target.Trail[0].Directory = ""
	if status.IMEExports()[0].Target.ID() != c.Export.Target.ID() {
		t.Fatal("核账视图共享可变范围")
	}
	if body, err := json.Marshal(status); err != nil || bytes.Contains(body, []byte(c.Export.Request)) || bytes.Contains(body, []byte(c.Export.Target.Exact)) {
		t.Fatal("公开权限清单包含私有导出依据")
	}
	checkIMEBackup(t, p, 5, r.ID, revoke.ID, c.Export.Request, c.Export.Target.Exact)
}

func TestIMEExportReadingChanged(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	c := imeApproval(t, p)
	c.Export.Last = IMEReading{Record: sample, Read: c.Export.Read}
	c.Export.Baseline = c.Export.Last
	receipt := approve(t, p, c)
	replacement := decision(Read, 4, '5')
	replacement.Source, replacement.Collection, replacement.IMEVersion = "ime", "personal", 1
	next := approve(t, p, replacement)
	if release, err := p.AcquireIMEExport(t.Context(), receipt.ID, c); release != nil || !errors.Is(err, ErrDenied) {
		t.Fatal("换读权后旧确认仍可用")
	}
	c.RequestKey, c.ExpectedRevision, c.Export.Read = strings.Repeat("6", 32), 5, next.ID
	for i := 0; i < 2; i++ {
		if _, _, err := p.Decide(t.Context(), c); !errors.Is(err, ErrDenied) {
			t.Fatal("接受旧回执上的过期读权")
		}
		if i == 0 {
			c.Export.Last.Read = next.ID
		} else {
			c.Export.Baseline.Read = next.ID
		}
	}
	approve(t, p, c)
	status, err := p.Status()
	if err != nil || len(status.IMEExports()) != 2 || status.IMEExports()[0].Grant != receipt.ID {
		t.Fatal("历史导出顺序不稳", err)
	}
}

func TestIMEExportExpiresAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	var cmd LocalCommand
	var r Receipt
	t.Run("只批准", func(t *testing.T) {
		p := accessPolicy(t, dir)
		cmd = imeApproval(t, p)
		r = approve(t, p, cmd)
	})
	p := accessPolicy(t, dir)
	ctx := t.Context()
	if _, fresh, err := p.Decide(ctx, cmd); err != nil || fresh {
		t.Fatal("重交原决定重复授权", err)
	}
	if _, done, err := p.BeginIMEExport(ctx, r.ID, cmd); done != nil || !errors.Is(err, ErrDenied) {
		if done != nil {
			done()
		}
		t.Fatal("重启后可据历史决定开始暂存", err)
	}
	if unlock, err := p.AcquireIMEExport(ctx, r.ID, cmd); unlock != nil || !errors.Is(err, ErrDenied) {
		t.Fatal("重启后可发布", err)
	}
	check, err := p.AcquireIMEReview(ctx, r.ID, cmd)
	if err != nil {
		t.Fatal("重启后无法复核", err)
	}
	check()
	s, err := p.Status()
	if err != nil || len(s.IMEExports()) != 1 {
		t.Fatal("丢失原目标", err)
	}
	for _, g := range s.Grants {
		if g.Action == Export {
			t.Fatal("旧导出仍可执行")
		}
	}
}

func TestIMEExportOnceAndVerify(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	cmd := imeApproval(t, p)
	r := approve(t, p, cmd)
	ctx := t.Context()
	_, done, err := p.BeginIMEExport(ctx, r.ID, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if _, again, e := p.BeginIMEExport(ctx, r.ID, cmd); again != nil || !errors.Is(e, ErrDenied) {
		t.Fatal("在途重复认领", e)
	}
	done()
	if _, again, err := p.BeginIMEExport(ctx, r.ID, cmd); again != nil || !errors.Is(err, ErrDenied) {
		t.Fatal("重复开工", err)
	}
	s, e := p.Status()
	if e != nil {
		t.Fatal(e)
	}
	for _, g := range s.Grants {
		if g.Action == Export {
			t.Fatal("已交还的许可仍然可见")
		}
	}
	if u, err := p.AcquireIMEExport(ctx, r.ID, cmd); u != nil || !errors.Is(err, ErrDenied) {
		t.Fatal("结束后能再次发布", err)
	}
	check, err := p.AcquireIMEReview(ctx, r.ID, cmd)
	if err != nil {
		t.Fatal("无法复核现场", err)
	}
	check()
	approve(t, p, LocalCommand{Action: Revoke, Grant: cmd.Export.Read, RequestKey: strings.Repeat("6", 32), ExpectedRevision: 4})
	if u, err := p.AcquireIMEReview(ctx, r.ID, cmd); u != nil || !errors.Is(err, ErrDenied) {
		t.Fatal("失权还能读取现场", err)
	}
}
