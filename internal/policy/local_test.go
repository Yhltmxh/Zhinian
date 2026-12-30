package policy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

func accessPolicy(t *testing.T, dir string) *Policy {
	t.Helper()
	d, err := local.OpenData(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Error(err)
		}
	})
	return New(d)
}

var sample = strings.Repeat("a", 64)
var variant = strings.Repeat("b", 64)

func decision(action Action, rev uint64, k byte) LocalCommand {
	c := LocalCommand{RequestKey: strings.Repeat(string(k), 32), ExpectedRevision: rev, Action: action, Source: "example", Collection: "sample"}
	if action != Collect {
		c.Records = []string{sample}
	}
	return c
}

func approve(t *testing.T, p *Policy, c LocalCommand) Receipt {
	t.Helper()
	if c.ExpectedIdentity == "" {
		c.ExpectedIdentity = identity(t, p)
	}
	r, fresh, err := p.Decide(t.Context(), c)
	if err != nil || !fresh || r.ID == "" || r.Revision != c.ExpectedRevision+1 || r.Current != r.Revision || r.Revoked {
		t.Fatalf("授权未落稳 %s %v", c.Action, err)
	}
	return r
}

func allowed(t *testing.T, p *Policy, want Access, ok bool) {
	t.Helper()
	unlock, err := p.Acquire(t.Context(), want)
	if unlock != nil {
		unlock()
	}
	if ok && (err != nil || unlock == nil) || !ok && (!errors.Is(err, ErrDenied) || unlock != nil) {
		t.Fatalf("动作 %s 期望允许=%v，结果 %v", want.Action, ok, err)
	}
}

func TestSeparateLocalUses(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	want := Access{Action: Read, Source: "example", Collection: "sample", Record: sample}
	allowed(t, p, want, false)
	input := decision(Collect, 0, '1')
	input.ExpectedIdentity = identity(t, p)
	once := approve(t, p, input)
	receive := Access{Grant: once.ID, Action: Collect, Source: "example", Collection: "sample"}
	allowed(t, p, receive, true)
	allowed(t, p, receive, false)
	if r, newDecision, err := p.Decide(t.Context(), input); err != nil || newDecision || r != once {
		t.Fatal("重交重复授予临时采集")
	}
	allowed(t, p, receive, false)
	allowed(t, p, want, false)
	save := decision(Store, 1, '2')
	persisted := approve(t, p, save)
	save.Records[0] = variant
	allowed(t, p, want, false)
	bound := Access{Grant: persisted.ID, Action: Store, Source: "example", Collection: "sample", Record: sample}
	allowed(t, p, bound, true)
	for _, change := range []func(*Access){
		func(a *Access) { a.Action = Read }, func(a *Access) { a.Action = "send" }, func(a *Access) { a.Grant = "" }, func(a *Access) { a.Grant = once.ID },
		func(a *Access) { a.Source = "other" }, func(a *Access) { a.Collection = "other" }, func(a *Access) { a.Record = variant },
	} {
		bad := bound
		change(&bad)
		allowed(t, p, bad, false)
	}
	read := approve(t, p, decision(Read, 2, '3'))
	allowed(t, p, want, true)
	want.Record = variant
	allowed(t, p, want, false)
	want.Record = sample
	approve(t, p, LocalCommand{RequestKey: strings.Repeat("4", 32), Action: Revoke, ExpectedRevision: 3, Grant: read.ID})
	allowed(t, p, want, false)
	allowed(t, p, bound, true)
}

func TestRetryAfterRevocationAndRestart(t *testing.T) {
	dir := t.TempDir()
	c := decision(Store, 0, 'a')
	var original Receipt
	var single Access
	t.Run("原进程", func(t *testing.T) {
		p := accessPolicy(t, dir)
		c.ExpectedIdentity = identity(t, p)
		original = approve(t, p, c)
		single = Access{Action: Collect, Source: "example", Collection: "sample", Grant: approve(t, p, decision(Collect, 1, 'd')).ID}
		approve(t, p, LocalCommand{RequestKey: strings.Repeat("b", 32), Action: Revoke, ExpectedRevision: 2, Grant: original.ID})
	})
	p := accessPolicy(t, dir)
	allowed(t, p, single, false)
	old, newDecision, err := p.Decide(t.Context(), c)
	if err != nil || newDecision || old.ID != original.ID || !old.Revoked || old.Revision != 1 || old.Current != 3 {
		t.Fatal("重启后重交恢复了旧许可", err)
	}
	frozen := Access{Grant: original.ID, Action: Store, Source: "example", Collection: "sample", Record: sample}
	allowed(t, p, frozen, false)
	for _, bad := range []LocalCommand{decision(Read, 0, 'a'), decision(Store, 1, 'a'), decision(Store, 0, 'c')} {
		bad.ExpectedIdentity = c.ExpectedIdentity
		if _, _, err := p.Decide(t.Context(), bad); !errors.Is(err, ErrConflict) {
			t.Fatal("未拒绝过期修订或同键异参", err)
		}
	}
	next := approve(t, p, decision(Store, 3, 'e'))
	allowed(t, p, frozen, false)
	frozen.Grant = next.ID
	allowed(t, p, frozen, true)
}

func TestLocalDecisionsRejected(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	for _, change := range []func(*LocalCommand){
		func(c *LocalCommand) { c.Action = "outside" },
		func(c *LocalCommand) { c.Action = Collect },
		func(c *LocalCommand) { c.Source = "unknown" },
		func(c *LocalCommand) { c.Collection = "" }, func(c *LocalCommand) { c.RequestKey = "bad" },
		func(c *LocalCommand) { c.Records = nil }, func(c *LocalCommand) { c.Records = []string{sample, sample} },
		func(c *LocalCommand) { c.Records = []string{"正文"} }, func(c *LocalCommand) { c.Grant = "arbitrary" },
	} {
		c := decision(Store, 0, '1')
		c.ExpectedIdentity = identity(t, p)
		change(&c)
		if got, fresh, err := p.Decide(t.Context(), c); !errors.Is(err, ErrDenied) || fresh || got.ID != "" {
			t.Fatal("接受了无依据的授权", err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := p.Decide(ctx, decision(Store, 0, '1')); !errors.Is(err, context.Canceled) {
		t.Fatal("请求断开仍生效")
	}
	if rev, err := p.Head(); err != nil || rev.Revision != 0 {
		t.Fatal("拒绝更改了策略")
	}
}

func TestConcurrentLocalDecisions(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	seen := identity(t, p)
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			c := decision(Store, 0, byte('1'+i%2))
			c.ExpectedIdentity = seen
			_, applied, err := p.Decide(t.Context(), c)
			if err != nil && !errors.Is(err, ErrConflict) {
				t.Error("未按当前修订排序", err)
			}
			if applied {
				accepted.Add(1)
			}
		})
	}
	wg.Wait()
	if rev, err := p.Head(); err != nil || rev.Revision != 1 || accepted.Load() != 1 {
		t.Fatal("并发决定未严格去重")
	}
}

func TestBrokenLocalPermissionsFailClosed(t *testing.T) {
	dir := t.TempDir()
	p := accessPolicy(t, dir)
	r := approve(t, p, decision(Store, 0, '1'))
	approve(t, p, LocalCommand{Action: Revoke, RequestKey: strings.Repeat("2", 32), ExpectedRevision: 1, Grant: r.ID})
	if err := os.WriteFile(filepath.Join(dir, "private", "policy", "local", "0.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Head(); !errors.Is(err, ErrUnverified) {
		t.Fatal("误读旧许可")
	}
	if f, err := p.Acquire(t.Context(), Access{Action: Store, Grant: r.ID, Source: "example", Collection: "sample", Record: sample}); f != nil || !errors.Is(err, ErrUnverified) {
		t.Fatal("损坏后仍可保存")
	}
	if _, _, err := p.Decide(t.Context(), decision(Store, 0, '3')); !errors.Is(err, ErrUnverified) {
		t.Fatal("覆盖了损坏证据")
	}
}

func TestTemporaryGrantExpires(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	now := time.Now()
	p.now = func() time.Time { return now }
	r := approve(t, p, decision(Collect, 0, '1'))
	now = now.Add(15 * time.Minute)
	allowed(t, p, Access{Grant: r.ID, Action: Collect, Source: "example", Collection: "sample"}, false)
}

func TestLocalCommitAndRevocation(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	read1 := approve(t, p, decision(Read, 0, '1'))
	read2 := approve(t, p, decision(Read, 1, '2'))
	seen := identity(t, p)
	want := Access{Source: "example", Collection: "sample", Action: Read, Record: sample}
	release, err := p.Acquire(t.Context(), want)
	if err != nil {
		t.Fatal(err)
	}
	// 权限检查与实际交付之间，撤销不能先完成。释放后下一次访问应拒绝，不能回退到 read1。
	if p.mu.TryLock() {
		p.mu.Unlock()
		t.Fatal("交付前已松开授权锁")
	}
	// 即使一次装配误建了第二个策略入口，也不能从旁路完成撤销。
	q := New(p.data)
	if q.mu.TryLock() {
		q.mu.Unlock()
		release()
		t.Fatal("同数据根的第二个入口越过尚未完成的受控提交")
	}
	returned := make(chan error, 1)
	revoke := LocalCommand{ExpectedIdentity: seen, RequestKey: strings.Repeat("3", 32), ExpectedRevision: 2, Action: Revoke, Grant: read2.ID}
	go func() { _, _, err := q.Decide(t.Context(), revoke); returned <- err }()
	release()
	if err := <-returned; err != nil {
		t.Fatal(err)
	}
	allowed(t, p, want, false)
	want.Grant = read1.ID
	allowed(t, p, want, false)
	if r, applied, err := p.Decide(t.Context(), revoke); err != nil || applied || r.Revision != 3 {
		t.Fatal("重交撤销重复生效")
	}
	revoke.ExpectedRevision = 3
	revoke.RequestKey = strings.Repeat("4", 32)
	if _, _, err := p.Decide(t.Context(), revoke); !errors.Is(err, ErrDenied) {
		t.Fatal("重复撤销被当成新授权")
	}
}

func TestMissingPermissionDirectoryCannotReviveGrant(t *testing.T) {
	dir := t.TempDir()
	p := accessPolicy(t, dir)
	original := decision(Store, 0, '1')
	original.ExpectedIdentity = identity(t, p)
	granted := approve(t, p, original)
	approve(t, p, LocalCommand{RequestKey: strings.Repeat("2", 32), ExpectedRevision: 1, Action: Revoke, Grant: granted.ID})
	if err := os.Rename(filepath.Join(dir, "private", "policy"), filepath.Join(dir, "evidence")); err != nil {
		t.Fatal(err)
	}
	restarted := New(p.data)
	if _, err := restarted.Head(); !errors.Is(err, ErrUnverified) {
		t.Error("把整份策略丢失当成新账户")
	}
	if _, applied, err := restarted.Decide(t.Context(), original); !errors.Is(err, ErrUnverified) || applied {
		t.Error("旧签收键重新授权", err)
	}
	if lock, err := restarted.Acquire(t.Context(), Access{Action: Store, Source: "example", Collection: "sample", Record: sample, Grant: granted.ID}); lock != nil || !errors.Is(err, ErrUnverified) {
		t.Fatal("原授权在策略缺失后再次有效")
	}
}

func TestFrozenGrantBelongsToItsDataRoot(t *testing.T) {
	c := decision(Store, 0, 'a')
	one := accessPolicy(t, t.TempDir())
	two := accessPolicy(t, t.TempDir())
	first := approve(t, one, c)
	second := approve(t, two, c)
	if first.ID == second.ID {
		t.Fatal("不同数据根复用授权 ID")
	}
	allowed(t, two, Access{Action: Store, Source: "example", Collection: "sample", Record: sample, Grant: first.ID}, false)
}

func TestPolicyNamespaceCannotBeSubstituted(t *testing.T) {
	dir := t.TempDir()
	first := accessPolicy(t, dir)
	approve(t, first, decision(Store, 0, '1'))
	other := t.TempDir()
	second := accessPolicy(t, other)
	approve(t, second, decision(Read, 0, '2'))
	// 换入另一根两代都完整的授权表，不应和本机身份匹配。
	if err := os.Rename(filepath.Join(dir, "private", "policy"), filepath.Join(dir, "before")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(other, "private", "policy"), filepath.Join(dir, "private", "policy")); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Head(); !errors.Is(err, ErrUnverified) {
		t.Fatal("接管了另一根的决定")
	}
}

func TestPolicyInitializationRestart(t *testing.T) {
	dir := t.TempDir()
	p := accessPolicy(t, dir)
	if err := p.initialize(&decisions{Schema: 1}); err != nil {
		t.Fatal(err)
	}
	d, err := p.load()
	if err != nil || len(d.Entries) != 0 {
		t.Fatal("空白策略不可读")
	}
	if err := os.Rename(filepath.Join(dir, "private", "identity"), filepath.Join(dir, "before")); err != nil {
		t.Fatal(err)
	}
	p = New(p.data)
	r := approve(t, p, decision(Store, 0, '1'))
	if r.ID != d.grantID(strings.Repeat("1", 32)) {
		t.Fatal("未从空白阶段恢复原身份")
	}
	if err := os.Rename(filepath.Join(dir, "private", "identity"), filepath.Join(dir, "missing")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Head(); !errors.Is(err, ErrUnverified) {
		t.Fatal("有决定时私自重建了身份")
	}
}

func identity(t *testing.T, p *Policy) string {
	t.Helper()
	h, err := p.Head()
	if err != nil || !versionPattern.MatchString(h.Identity) {
		t.Fatal("无法取得策略身份", err)
	}
	return h.Identity
}

func TestOldDecisionAfterLosingBothRecords(t *testing.T) {
	dir := t.TempDir()
	c := decision(Read, 0, 'a')
	t.Run("已撤销后两表均移出", func(t *testing.T) {
		p := accessPolicy(t, dir)
		c.ExpectedIdentity = identity(t, p)
		grant := approve(t, p, c)
		if identity(t, p) != c.ExpectedIdentity {
			t.Fatal("首次决定改换身份")
		}
		approve(t, p, LocalCommand{Action: Revoke, RequestKey: strings.Repeat("b", 32), ExpectedIdentity: c.ExpectedIdentity, ExpectedRevision: 1, Grant: grant.ID})
		for _, name := range []string{"identity", "policy"} {
			if err := os.Rename(filepath.Join(dir, "private", name), filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := p.Head(); !errors.Is(err, ErrUnverified) {
			t.Error("运行中遗失身份仍可重新授权")
		}
	})
	p := accessPolicy(t, dir)
	if r, applied, err := p.Decide(t.Context(), c); !errors.Is(err, ErrConflict) || applied || r.ID != "" {
		t.Error("原命令复活了已撤销的读权", err)
	}
	allowed(t, p, Access{Action: Read, Source: "example", Collection: "sample", Record: sample}, false)
	if identity(t, p) == c.ExpectedIdentity {
		t.Error("沿用已丢失的身份")
	}
	if _, err := os.Stat(filepath.Join(dir, "private", "policy")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("冲突重交重建了表")
	}
}

func TestBlankPolicyIdentityIsBoundBeforeFirstDecision(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	q := New(p.data)
	c := decision(Read, 0, '1')
	c.ExpectedIdentity = identity(t, p)
	if _, fresh, err := q.Decide(t.Context(), c); !errors.Is(err, ErrConflict) || fresh {
		t.Fatal("另一空白入口接收了非本次的首次决定")
	}
	approve(t, p, c)
	if identity(t, q) != c.ExpectedIdentity {
		t.Fatal("第二入口没有读到已提交的身份")
	}
	c.ExpectedIdentity = ""
	if _, fresh, err := p.Decide(t.Context(), c); !errors.Is(err, ErrConflict) || fresh {
		t.Fatal("旧键丢失身份仍算同一次决定")
	}
}

func TestSeparateCollections(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	c := decision(Read, 0, '8')
	c.Source, c.Collection = "chatgpt", "set-1"
	approve(t, p, c)
	for _, want := range []Access{
		{Action: Read, Source: "example", Collection: "sample", Record: sample},
		{Action: Read, Source: c.Source, Collection: "set-2", Record: sample},
		{Action: Read, Source: c.Source, Collection: c.Collection, Record: sample},
	} {
		allowed(t, p, want, want.Source == c.Source && want.Collection == c.Collection)
	}
	c.Collection = "set-01"
	if c.valid() {
		t.Fatal("允许集合别名")
	}
}
