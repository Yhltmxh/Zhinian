package policy

import (
	"errors"
	"testing"
)

func TestAssignmentGuardRequiresReadAndNoOtherPurpose(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	c := decision(Classify, 0, '2')
	c.ExpectedIdentity = identity(t, p)
	c.Assignment = &Assignment{Conversation: "C" + variant, Digest: sample}
	ctx := t.Context()
	if release, err := p.BeginClassification(ctx, c); !errors.Is(err, ErrDenied) || release != nil {
		t.Fatal("无权写入分类")
	}
	approve(t, p, decision(Read, 0, '1'))
	if release, err := p.BeginClassification(ctx, c); !errors.Is(err, ErrConflict) || release != nil {
		t.Fatal("旧修订可写")
	}
	c.ExpectedRevision = 1
	for _, change := range []func(*LocalCommand){
		func(x *LocalCommand) { x.Assignment = nil }, func(x *LocalCommand) { x.Assignment.Digest = "?" }, func(x *LocalCommand) { x.Assignment.Conversation = "bad" },
		func(x *LocalCommand) { x.Action = Read }, func(x *LocalCommand) { x.Backup = &BackupScope{} }, func(x *LocalCommand) { x.Rule = &Rule{} }, func(x *LocalCommand) { x.Records = []string{variant} },
		func(x *LocalCommand) { x.Intake = "X" }, func(x *LocalCommand) { x.Grant = "G" + sample },
	} {
		bad, v := c, *c.Assignment
		bad.Assignment = &v
		change(&bad)
		if release, err := p.BeginClassification(ctx, bad); !errors.Is(err, ErrDenied) || release != nil {
			t.Fatal("分类落盘入口接受错参")
		}
		if _, _, err := p.Decide(ctx, bad); !errors.Is(err, ErrDenied) {
			t.Fatal("分类切换接受错参")
		}
	}
	r := approve(t, p, c)
	if release, err := p.BeginClassification(ctx, c); err != nil || release != nil {
		t.Fatal("重交写文件")
	}
	if s, err := p.Status(); err != nil || len(s.Grants) != 1 || s.CategoryDigest("C"+variant) != sample {
		t.Fatal("分类混入许可")
	}
	for _, action := range []Action{Revoke, DropRule} {
		if _, _, err := p.Decide(ctx, LocalCommand{Action: action, ExpectedIdentity: c.ExpectedIdentity, ExpectedRevision: 2, Grant: r.ID, RequestKey: decision(Read, 2, '3').RequestKey}); !errors.Is(err, ErrDenied) {
			t.Fatal("无关入口覆盖分类")
		}
	}
}
