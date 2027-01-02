package policy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func simulationFixture(t *testing.T, roots ...string) (*Policy, ModelPlan, LocalCommand) {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	p := accessPolicy(t, t.TempDir())
	dir := t.TempDir()
	if len(roots) > 0 {
		dir = roots[0]
	}
	if err := os.WriteFile(filepath.Join(dir, "合成.md"), []byte("---\ntitle: 测试\n---\n"), 0600); err != nil {
		t.Fatal(err)
	}
	v, err := p.data.OpenVault(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	docs, err := v.Markdown(ctx)
	if err != nil || len(docs.Files) != 1 {
		t.Fatal("合成主库不可用", err)
	}
	doc := docs.Files[0]
	pin, _, err := v.PinMarkdown(ctx, doc.Path, doc.Base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := pin.Close(); err != nil {
			t.Error(err)
		}
	})
	root := decision(Read, 0, '1')
	root.Source, root.Collection, root.Records = "markdown", "vault", []string{v.Identity()}
	directory := Access{Action: Read, Source: "markdown", Collection: "vault", Record: v.Identity(), Grant: approve(t, p, root).ID}
	word := decision(Read, 1, '2')
	word.Source, word.Collection = "ime-note", "title"
	field := Access{Action: Read, Source: "ime-note", Collection: "title", Record: sample, Grant: approve(t, p, word).ID}
	proof, err := ProveNote(pin, directory, []NotePart{{Read: field, Version: variant, Text: "测试"}})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := proof.Bind([]Fragment{{Ref: "s1", Field: "title", Text: "测试"}}, FixedWordTemplate("合成用途", "合成步骤", "1", "合成指令"), variant)
	if err != nil {
		t.Fatal(err)
	}
	c := LocalCommand{ExpectedIdentity: identity(t, p), ExpectedRevision: 2, RequestKey: strings.Repeat("3", 32), Action: Simulate}
	return p, plan, c
}

func issuePreview(t *testing.T, p *Policy, plan ModelPlan, active string) PreviewSeal {
	t.Helper()
	h, err := p.Head()
	if err != nil {
		t.Fatal(err)
	}
	ticket, grant, err := p.PreviewWords(t.Context(), h, plan, nil)
	if err != nil || !versionPattern.MatchString(ticket.Seal) || ticket.Expires <= p.now().Unix() || grant != active {
		t.Fatal("未按当前范围签发短时预览", err)
	}
	if rechecked, id, err := p.PreviewWords(t.Context(), h, plan, &ticket); err != nil || rechecked != ticket || id != active {
		t.Fatal("无法核对预览", err)
	}
	return ticket
}

func TestWordApprovalSeparateAndIdempotent(t *testing.T) {
	p, plan, c := simulationFixture(t)
	ctx := t.Context()
	ticket := issuePreview(t, p, plan, "")
	once, fresh, err := p.ApproveWords(ctx, c, plan, plan.Digest(), ticket)
	if err != nil || !fresh || once.Revision != 3 || once.Current != 3 || once.Revoked {
		t.Fatal("未记录模拟决定", err)
	}
	if r, fresh, err := p.ApproveWords(ctx, c, plan, plan.Digest(), ticket); err != nil || fresh || r != once {
		t.Fatal("重交重复生效", err)
	}
	state, err := p.Status()
	if err != nil || len(state.Grants) != 3 || state.Grants[0].Action != Simulate || state.Grants[0].ID != once.ID || state.Grants[0].Expires != ticket.Expires || state.Grants[0].Count != 1 {
		t.Fatal("模拟决定未能独立撤销", err)
	}
	issuePreview(t, p, plan, once.ID)
	// 模拟许可无执行能力，不能作为其他用途的存取依据。
	for _, action := range []Action{Read, Collect, Store, Export, Backup, Simulate, "send"} {
		allowed(t, p, Access{Grant: once.ID, Action: action, Source: "ime-model", Collection: "dictionary", Record: plan.Digest()}, false)
	}
	d, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	forged := d.Entries[2].Command
	forged.ExpectedRevision = 3
	forged.RequestKey = strings.Repeat("9", 32)
	if _, _, err := p.Decide(ctx, forged); !errors.Is(err, ErrDenied) {
		t.Fatal("绕过原件核对直接签发", err)
	}
	for _, mutate := range []func(*LocalCommand){
		func(v *LocalCommand) { v.Source = "ime" }, func(v *LocalCommand) { v.Collection = "sample" }, func(v *LocalCommand) { v.Action = Read }, func(v *LocalCommand) { v.Records = nil }, func(v *LocalCommand) { v.Grant = once.ID }, func(v *LocalCommand) { v.Intake = once.ID }, func(v *LocalCommand) { v.Backup = &BackupScope{} },
	} {
		bad := forged
		mutate(&bad)
		if bad.valid() {
			t.Fatal("混合批准范围被接受")
		}
	}
	changed := ticket
	changed.Expires++
	if _, _, err := p.ApproveWords(ctx, c, plan, plan.Digest(), changed); !errors.Is(err, ErrConflict) {
		t.Fatal("同键改变期限", err)
	}
	revoked := approve(t, p, LocalCommand{Action: Revoke, Grant: once.ID, ExpectedRevision: 3, RequestKey: strings.Repeat("4", 32)})
	if r, fresh, err := p.ApproveWords(ctx, c, plan, plan.Digest(), ticket); err != nil || fresh || !r.Revoked || r.Current != 4 {
		t.Fatal("重交恢复了撤销的决定", err)
	}
	issuePreview(t, p, plan, "")
	checkIMEBackup(t, p, 4, "ime-model", once.ID, revoked.ID, plan.Digest(), ticket.Seal)
}

func TestWordPreviewExpiryAndReplay(t *testing.T) {
	p, plan, c := simulationFixture(t)
	ctx := t.Context()
	now := time.Now()
	p.now = func() time.Time { return now }
	ticket := issuePreview(t, p, plan, "")
	if ticket.Expires != now.Add(15*time.Minute).Unix() {
		t.Fatal("有效期应由后台固定")
	}
	h, err := p.Head()
	if err != nil {
		t.Fatal(err)
	}
	now = time.Unix(ticket.Expires, 0)
	if _, _, err := p.PreviewWords(ctx, h, plan, &ticket); err == nil {
		t.Fatal("过期预览仍能交付")
	}
	if _, fresh, err := p.ApproveWords(ctx, c, plan, plan.Digest(), ticket); err == nil || fresh {
		t.Fatal("过期后批准")
	}
	ticket = issuePreview(t, p, plan, "")
	once, fresh, err := p.ApproveWords(ctx, c, plan, plan.Digest(), ticket)
	if err != nil || !fresh {
		t.Fatal(err)
	}
	now = time.Unix(ticket.Expires, 0)
	if r, fresh, err := p.ApproveWords(ctx, c, plan, plan.Digest(), ticket); err != nil || fresh || r != once {
		t.Fatal("过期后未按原决定核账", err)
	}
	issuePreview(t, p, plan, "")
	status, err := p.Status()
	if err != nil || len(status.Grants) != 2 {
		t.Fatal("重交后过期许可恢复")
	}
}

func TestWordPreviewNoRebinding(t *testing.T) {
	p, plan, c := simulationFixture(t)
	ctx := t.Context()
	ticket := issuePreview(t, p, plan, "")
	for _, change := range []func(*ModelPlan, *LocalCommand, *PreviewSeal){
		func(v *ModelPlan, _ *LocalCommand, _ *PreviewSeal) { v.recipient = sample },
		func(v *ModelPlan, _ *LocalCommand, _ *PreviewSeal) { v.template = sample },
		func(_ *ModelPlan, v *LocalCommand, _ *PreviewSeal) { v.ExpectedIdentity = sample },
		func(_ *ModelPlan, v *LocalCommand, _ *PreviewSeal) { v.ExpectedRevision-- },
		func(_ *ModelPlan, v *LocalCommand, _ *PreviewSeal) { v.Action = Read },
		func(_ *ModelPlan, _ *LocalCommand, v *PreviewSeal) { v.Expires++ },
		func(_ *ModelPlan, _ *LocalCommand, v *PreviewSeal) { v.Seal = sample },
	} {
		altered, cmd, stamp := plan, c, ticket
		change(&altered, &cmd, &stamp)
		if _, fresh, err := p.ApproveWords(ctx, cmd, altered, altered.Digest(), stamp); err == nil || fresh {
			t.Fatal("接受了旧预览或替换的依据")
		}
	}
	if _, _, err := New(p.data).ApproveWords(ctx, c, plan, plan.Digest(), ticket); err == nil {
		t.Fatal("重启后继续签发旧预览")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := p.ApproveWords(cancelled, c, plan, plan.Digest(), ticket); !errors.Is(err, context.Canceled) {
		t.Fatal("取消后仍签发", err)
	}
	if h, err := p.Head(); err != nil || h.Revision != 2 {
		t.Fatal("拒绝路径改变了权限")
	}
	if err := plan.note.pin.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.ApproveWords(ctx, c, plan, plan.Digest(), ticket); err == nil {
		t.Fatal("未持有原件仍批准")
	}
}

func TestWordScopeHoldsActualPinnedVersion(t *testing.T) {
	for _, name := range []string{"同内容副本.md", "合成.md"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			p, plan, c := simulationFixture(t, dir)
			ctx := t.Context()
			ticket := issuePreview(t, p, plan, "")
			if err := plan.note.pin.Close(); err != nil {
				t.Fatal(err)
			}
			content := "---\ntitle: 测试\n---\n"
			if name == "合成.md" {
				content += "外改"
			}
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			vault, err := p.data.OpenVault("")
			if err != nil {
				t.Fatal(err)
			}
			docs, err := vault.Markdown(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, doc := range docs.Files {
				if doc.Path != name {
					continue
				}
				other, _, err := vault.PinMarkdown(ctx, name, doc.Base)
				if err != nil {
					t.Fatal(err)
				}
				defer other.Close()
				parts := []NotePart{{Read: plan.note.parts[0].read, Version: variant, Text: "测试"}}
				proof, err := ProveNote(other, plan.note.directory, parts)
				if err != nil {
					t.Fatal(err)
				}
				next, err := proof.Bind([]Fragment{{Ref: "s1", Field: "title", Text: "测试"}}, FixedWordTemplate("合成用途", "合成步骤", "1", "合成指令"), variant)
				if err != nil {
					t.Fatal(err)
				}
				if next.Digest() == plan.Digest() {
					t.Error("实际固定的文件或整份版本未入范围")
				}
				if _, fresh, err := p.ApproveWords(ctx, c, next, next.Digest(), ticket); err == nil || fresh {
					t.Error("更换固定原件后仍沿用旧预览")
				}
				return
			}
			t.Fatal("缺合成笔记")
		})
	}
}

func TestWordExpirationBoundary(t *testing.T) {
	for _, mode := range []string{"approve", "match", "clock", "record"} {
		t.Run(mode, func(t *testing.T) {
			p, plan, c := simulationFixture(t)
			ctx := t.Context()
			ticket := issuePreview(t, p, plan, "")
			if mode == "match" || mode == "record" {
				if _, fresh, err := p.ApproveWords(ctx, c, plan, plan.Digest(), ticket); err != nil || !fresh {
					t.Fatal(err)
				}
			}
			h, err := p.Head()
			if err != nil {
				t.Fatal(err)
			}
			cutoff := time.Unix(ticket.Expires, 0)
			calls := 0
			p.now = func() time.Time {
				calls++
				if calls == 1 && (mode == "approve" || mode == "match") {
					return cutoff.Add(-time.Millisecond)
				}
				return cutoff
			}
			switch mode {
			case "approve":
				if _, fresh, err := p.ApproveWords(ctx, c, plan, plan.Digest(), ticket); err == nil || fresh {
					t.Fatal("最后核对已到期仍批准")
				}
			case "match":
				if _, id, err := p.PreviewWords(ctx, h, plan, nil); err != nil || id != "" {
					t.Fatal("重查返回刚过期的旧批准", err)
				}
			case "clock":
				if _, _, err := p.PreviewWords(ctx, h, plan, &ticket); err == nil {
					t.Fatal("到期仍可交付")
				}
				p.now = func() time.Time { return cutoff.Add(-time.Second) }
				if _, fresh, err := p.ApproveWords(ctx, c, plan, plan.Digest(), ticket); err == nil || fresh {
					t.Fatal("回拨时钟复活已过期的预览")
				}
			case "record":
				if s, err := p.Status(); err != nil || len(s.Grants) != 2 {
					t.Fatal("批准到期仍可见")
				}
				p.now = func() time.Time { return cutoff.Add(-time.Second) }
				if s, err := p.Status(); err != nil || len(s.Grants) != 2 {
					t.Fatal("回拨时钟复活已过期的记录")
				}
			}
		})
	}
}

func TestSimulationObservedTime(t *testing.T) {
	for _, mode := range []string{"restart", "commit", "same-second"} {
		t.Run(mode, func(t *testing.T) {
			p, plan, c := simulationFixture(t)
			ctx := t.Context()
			now := time.Unix(time.Now().Unix()+1, 800000000)
			p.now = func() time.Time { return now }
			ticket := issuePreview(t, p, plan, "")
			cutoff := time.Unix(ticket.Expires, 0)
			if mode == "commit" {
				calls := 0
				p.now = func() time.Time {
					calls++
					if calls == 3 {
						return cutoff
					}
					return cutoff.Add(-time.Second)
				}
				for range 2 {
					if _, fresh, err := p.ApproveWords(ctx, c, plan, plan.Digest(), ticket); err == nil || fresh {
						t.Fatal("提交时已到期的预览在回拨后被批准")
					}
				}
				return
			}
			r, _, err := p.ApproveWords(ctx, c, plan, plan.Digest(), ticket)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "same-second" {
				now = now.Add(-600 * time.Millisecond)
				h, _ := p.Head()
				if _, _, err := p.PreviewWords(ctx, h, plan, nil); err == nil {
					t.Fatal("同秒回拨期间仍允许新批准")
				}
				return
			}
			now = cutoff
			if s, err := p.Status(); err != nil || len(s.Grants) != 2 {
				t.Fatal("未观测到到期")
			}
			reopened := New(p.data)
			reopened.now = func() time.Time { return cutoff.Add(-time.Second) }
			if s, err := reopened.Status(); err != nil || len(s.Grants) != 2 {
				t.Fatal("重启回拨后已到期批准再次生效")
			}
			issuePreview(t, reopened, plan, "")
			if old, newDecision, err := reopened.ApproveWords(ctx, c, plan, plan.Digest(), ticket); err != nil || newDecision || old != r {
				t.Fatal("丢失历史回执", err)
			}
		})
	}
}

func TestWordApprovalDuringClockRecovery(t *testing.T) {
	p, plan, c := simulationFixture(t)
	ctx := t.Context()
	now := time.Unix(time.Now().Unix()+1, 800000000)
	p.now = func() time.Time { return now }
	ticket := issuePreview(t, p, plan, "")
	once, _, err := p.ApproveWords(ctx, c, plan, plan.Digest(), ticket)
	if err != nil {
		t.Fatal(err)
	}
	again := issuePreview(t, p, plan, once.ID)
	c.RequestKey, c.ExpectedRevision = strings.Repeat("5", 32), once.Current
	calls := 0
	p.now = func() time.Time {
		calls++
		if calls == 1 {
			return now.Add(-600 * time.Millisecond)
		}
		return now
	}
	if _, fresh, err := p.ApproveWords(ctx, c, plan, plan.Digest(), again); err == nil || fresh {
		t.Fatal("回拨复原间隙对已批准的同一范围再次签收")
	}
	issuePreview(t, p, plan, once.ID)
}

func TestWordApprovalObservedExpiryDuringClockRecovery(t *testing.T) {
	p, plan, c := simulationFixture(t)
	now := time.Now().Add(time.Second)
	p.now = func() time.Time { return now }
	ticket := issuePreview(t, p, plan, "")
	cutoff := time.Unix(ticket.Expires, 0)
	now = cutoff.Add(-time.Second)
	if _, err := p.Status(); err != nil {
		t.Fatal(err)
	}
	calls := 0
	p.now = func() time.Time {
		calls++
		switch calls {
		case 1:
			return cutoff.Add(-2 * time.Second)
		case 2:
			return cutoff
		default:
			return now
		}
	}
	for range 2 {
		if _, fresh, err := p.ApproveWords(t.Context(), c, plan, plan.Digest(), ticket); err == nil || fresh {
			t.Fatal("已观察到截止时刻，回拨后仍批准了过期的预览")
		}
	}
}
