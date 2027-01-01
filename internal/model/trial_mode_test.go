package model

import (
	"errors"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/distill"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 直接从协议入口验证运行模式，不能只依赖工作台隐藏按钮或 app 过滤会话。
func TestDeepSeekCannotSignOrdinaryOrBorrowDemo(t *testing.T) {
	ctx := t.Context()
	d := open(t, t.TempDir())
	p, note := offlineCase(t, d)
	demo := chatCase(t, d, p, "7", note.Recipient)
	r := Recipient{Mode: "isolated", Target: id("1"), KeyVersion: id("2"), Revision: 1, Profile: deepProfile()}
	x, err := chat.Compose(ctx, d, p, *sessionBase(demo), chat.Input{Question: "本机演示不能切入隔离传输"}, nil, 8192)
	if err != nil {
		t.Fatal(err)
	}
	h, err := p.Head()
	if err != nil {
		t.Fatal(err)
	}
	plan, err := (Request{Recipient: r, Dialogue: &x}).Plan()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.PreviewChat(ctx, h, plan, nil); err == nil {
		t.Error("隔离计划借用了演示会话的读写权限")
	}
	r.Mode, r.Target = "local", ""
	note.Recipient = r
	note.Template = distill.WordObjectTemplate()
	plan, err = note.Plan()
	if err != nil {
		t.Fatal(err)
	}
	ticket, _, err := p.PreviewWords(ctx, h, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := policy.LocalCommand{ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, RequestKey: strings.Repeat("9", 32), Action: policy.Offline}
	if _, _, err = p.ApproveIsolated(ctx, c, plan, plan.Digest(), ticket, true); !errors.Is(err, policy.ErrDenied) {
		t.Error("普通预览获得了回环发送批准", err)
	}
	if _, _, err = p.ApproveOffline(ctx, c, plan, plan.Digest(), ticket); !errors.Is(err, policy.ErrDenied) {
		t.Error("普通预览获得了固定演示批准", err)
	}
	if after, _ := p.Head(); after != h {
		t.Error("拒绝的批准改变了账本")
	}
}

func TestDeepSeekNoBorrowAcrossThreePurposes(t *testing.T) {
	d := open(t, t.TempDir())
	tr := testTrial(t, nil)
	p, all := deepRequests(t, d, tr.Trial)
	for i := range all {
		all[i], _ = approveDeep(t, p, all[i], []string{"8", "9", "c"}[i])
	}
	for i, v := range all {
		for j, w := range all {
			if i == j {
				continue
			}
			q := v
			q.Job, q.Approval = w.Job, w.Approval
			if _, e := Call(t.Context(), d, p, q, tr.Trial); e == nil {
				t.Errorf("用途 %d 借用 %d 的批准", i, j)
			}
		}
	}
	tr.counts(t, 0)
	report, e := UsageReport(t.Context(), d)
	if e != nil || len(report.Tasks) != 0 {
		t.Fatal("串用批准登记了尝试", e)
	}
}
