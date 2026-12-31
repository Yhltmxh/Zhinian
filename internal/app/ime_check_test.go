package app

import (
	"os"
	"testing"
)

func TestIMEWordSourceChecks(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	v, rows := chosenTrial(t, f, "sample")
	check := func(q IMESourceCheck, want bool) {
		t.Helper()
		before, err := a.policy.Head()
		if err != nil {
			t.Fatal(err)
		}
		after, err := a.CheckIMESources(ctx, q)
		if (err == nil) != want || want && after != before {
			t.Errorf("来源复核不符，预期可用 %t，错误 %v", want, err)
		}
	}
	versions := []IMERef{f.base}
	draft := IMESourceCheck{Versions: versions, Tickets: []string{v.Items[0].Ticket}}
	check(IMESourceCheck{}, false)
	check(IMESourceCheck{Versions: []IMERef{{Version: 1, Read: v.Read}}}, false)
	check(IMESourceCheck{Versions: versions, Tickets: []string{"伪造"}}, false)
	check(draft, true)
	commitRows(t, a, acceptRows(t, a, f.base, rows))
	check(draft, false)
	h, err := a.ListIME(ctx)
	if err != nil || h.Versions[0].Linked {
		t.Fatal("未授权版本暴露来源")
	}
	second := allowVersion(t, a, 2)
	out := openVersion(t, a, second)
	// 保存版中的编辑仍受来源限制，即使没有新增采用。
	next := handRows(out.Rows)
	next[1].Origin = next[1].ID
	next[1].Code = "zhong qing yin hang"
	commitRows(t, a, acceptRows(t, a, second, next))
	third := allowVersion(t, a, 3)
	h, err = a.ListIME(ctx)
	if err != nil || !h.Versions[0].Linked || !h.Versions[1].Linked || h.Versions[2].Linked {
		t.Error("清单未如实标注需复核的已读版本", err)
	}
	h.Versions[0].Linked = false
	if a.ConfirmDelivery(ctx, h) == nil {
		t.Error("交付中摘掉来源标记仍放行")
	}
	visible := IMESourceCheck{Versions: []IMERef{third, f.base, second}}
	check(visible, true)
	if err := os.WriteFile(f.file, []byte(dictionaryNote+"仅改正文"), 0600); err != nil {
		t.Fatal(err)
	}
	check(visible, false)
	check(IMESourceCheck{Versions: []IMERef{third}}, false)
	check(IMESourceCheck{Versions: versions}, true)
}

func TestIMEWordPendingCheck(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	a.imeDemo = true
	q := sampleChoice(f.choose(t), f.base)
	v := preparedReview(t, a, q)
	draft := IMESourceCheck{Tickets: []string{v.Items[0].Ticket}}
	if _, err := a.CheckIMESources(ctx, draft); err != nil {
		t.Fatal("持有当前候选仍未通过", err)
	}
	if _, err := a.ReviewIME(ctx, reviewCmd(v, 1, "hold", "b")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.CheckIMESources(ctx, draft); err == nil {
		t.Fatal("另一页已暂缓但旧票通过")
	}
}
