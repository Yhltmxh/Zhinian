package policy

import (
	"errors"
	"testing"
	"time"
)

func chatDecision(t *testing.T, p *Policy, action Action, rev uint64, k byte) Receipt {
	t.Helper()
	c := decision(action, rev, k)
	c.Source, c.Collection, c.Records = "chat", "offline", []string{sample}
	return approve(t, p, c)
}

func TestChatAccessSeparatesStoreReadAndRevocation(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	g := chatDecision(t, p, Store, 0, '1')
	s, err := p.Status()
	if err != nil || s.ReadGrant("chat", "offline", sample) != "" || s.ChatStore(sample) != g.ID {
		t.Fatal("保存没有授予读取", err)
	}
	read := chatDecision(t, p, Read, 1, '2')
	release, err := p.Acquire(t.Context(), Access{Grant: read.ID, Action: Read, Source: "chat", Collection: "offline", Record: sample})
	if err != nil {
		t.Fatal(err)
	}
	release()
	approve(t, p, LocalCommand{Action: Revoke, RequestKey: decision(Read, 2, '3').RequestKey, ExpectedRevision: 2, Grant: g.ID})
	s, err = p.Status()
	if err != nil || s.ChatStore(sample) != "" || s.ReadGrant("chat", "offline", sample) != read.ID {
		t.Fatal("撤保存权只阻止新写入", err)
	}
	if _, err := p.Acquire(t.Context(), Access{Grant: g.ID, Action: Store, Source: "chat", Collection: "offline", Record: sample}); !errors.Is(err, ErrDenied) {
		t.Error("旧许可不能继续写入")
	}
}

func TestDialogueApprovalBindsOrderRoleAndPriorGrants(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	store, read := chatDecision(t, p, Store, 0, '1'), chatDecision(t, p, Read, 1, '2')
	q := Dialogue{Session: sample, Version: variant, Store: store.ID, Read: read.ID, Step: Ask, Template: "questions-v1", History: []string{sample},
		Messages: []Message{{"system", "指令"}, {"user", "首问"}, {"assistant", "回答"}, {"user", "追问"}}}
	plan, err := q.Bind(variant)
	if err != nil {
		t.Fatal(err)
	}
	h, _ := p.Head()
	ticket, err := p.PreviewChat(t.Context(), h, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := LocalCommand{ExpectedIdentity: h.Identity, ExpectedRevision: 2, RequestKey: decision(Read, 2, '3').RequestKey, Action: Offline}
	r, _, err := p.ApproveOffline(t.Context(), c, plan, plan.Digest(), ticket)
	if err != nil {
		t.Fatal(err)
	}
	check := func(plan ModelPlan, want bool) {
		t.Helper()
		grant, release, err := p.AcquireOffline(t.Context(), r.ID, plan)
		if err == nil {
			defer release()
		}
		if want != (err == nil) || want && (!grant.Current() || grant.Step != Ask) {
			t.Fatal("本轮仅能用原批准的上下文", err)
		}
	}
	check(plan, true)
	q.Messages[1].Content = "替换"
	other, _ := q.Bind(variant)
	check(other, false)
	q.Messages[1].Role = "assistant"
	if _, err = q.Bind(variant); err == nil {
		t.Fatal("拒绝伪造角色")
	}
	q.Messages[1] = Message{"user", "首问"}
	q.Version = sample
	changed, _ := q.Bind(variant)
	check(changed, false)
	approve(t, p, LocalCommand{Action: Revoke, RequestKey: decision(Read, 3, '4').RequestKey, ExpectedRevision: 3, Grant: read.ID})
	check(plan, false)
}

func TestChatOriginalModeAndCreation(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	created := time.Now().UTC()
	p.now = func() time.Time { return created }
	chatDecision(t, p, Store, 0, '1')
	chatDecision(t, p, Read, 1, '2')
	p.now = func() time.Time { return created.Add(time.Minute) }
	change := decision(Store, 2, '3')
	change.Source, change.Collection, change.ExpectedIdentity, change.ChatMode = "chat", "offline", identity(t, p), "isolated"
	if _, _, err := p.Decide(t.Context(), change); !errors.Is(err, ErrConflict) {
		t.Fatal("重复保存改变了会话的模式", err)
	}
	chatDecision(t, p, Store, 2, '3')
	status, err := New(p.data).Status()
	if err != nil || !status.ChatIn(sample, "") || !status.ChatCreated(sample).Equal(created) {
		t.Fatal("重复保存改写了初次创建的信息", err)
	}
}

// 历史文件带旧的词典标签时仍能延续读写许可，新请求不能再写这个字段或借它扩大用途。
func TestChatLegacyLabelIsReadOnly(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	c := decision(Store, 0, '1')
	c.Source, c.Collection, c.ExpectedIdentity = "chat", "offline", identity(t, p)
	c.ChatMode, c.LegacyChatKind = "live", "dictionary"
	if _, _, err := p.Decide(t.Context(), c); !errors.Is(err, ErrDenied) {
		t.Fatal("新建仍可指定历史标签", err)
	}
	// 直接组装旧版曾落盘的决定，重启后只走当前的公开读取与新建接口。
	store, created, err := p.decide(t.Context(), c, nil)
	if err != nil || !created {
		t.Fatal("不能构造旧版会话", err)
	}
	p = New(p.data)
	read := chatDecision(t, p, Read, 1, '2')
	s, err := p.Status()
	if err != nil || !s.ChatIn(sample, "live") || s.ChatStore(sample) != store.ID {
		t.Fatal("旧版记录丢失许可或改变了运行模式", err)
	}
	d := Dialogue{Session: sample, Store: store.ID, Read: read.ID, Version: variant, Step: Ask, Template: "ask-v1", Messages: []Message{{"system", "指令"}, {"user", "日常问题"}}}
	for _, template := range []string{"ask-v1", ToolsV1, ToolsV2, IntentV3} {
		d.Template = template
		if template != "ask-v1" {
			d.Step = Understand
		}
		plan, err := d.Bind(variant)
		if err != nil || !plan.Completion("live", sample).Valid(s) || plan.Completion("isolated", sample).Valid(s) {
			t.Fatalf("旧类型影响本轮用途 %s: %v", template, err)
		}
	}
	d.Step, d.Template = Ask, ToolsV2
	if _, err := d.Bind(variant); err == nil {
		t.Fatal("工具模板不能交给问答用途")
	}
}

func TestChatNewStoreRevocationNeverRevivesOlderGrant(t *testing.T) {
	p := accessPolicy(t, t.TempDir())
	first := decision(Store, 0, '1')
	first.Source, first.Collection, first.ExpectedIdentity = "chat", "offline", identity(t, p)
	old := approve(t, p, first)
	latest := chatDecision(t, p, Store, 1, '2')
	for i := 0; i < 2; i++ {
		s, err := p.Status()
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range s.Grants {
			if g.ID == old.ID {
				t.Error("旧许可不再有效，不能列入清单")
			}
		}
		unlock, err := p.Acquire(t.Context(), Access{Action: Store, Grant: old.ID, Source: "chat", Collection: "offline", Record: sample})
		if err == nil {
			unlock()
			t.Error("不得使用被覆盖的保存许可")
		}
		unlock, err = p.AcquireStore(t.Context(), old.ID, first)
		if err == nil {
			unlock()
			t.Error("原命令不能恢复已被覆盖的许可")
		}
		if i == 0 {
			approve(t, p, LocalCommand{Action: Revoke, RequestKey: decision(Read, 2, '3').RequestKey, ExpectedRevision: 2, Grant: latest.ID})
		}
	}
}

func TestChatConfirmRequiresSameSessionAndCurrentPreview(t *testing.T) {
	for _, stale := range []bool{false, true} {
		p := accessPolicy(t, t.TempDir())
		chatDecision(t, p, Store, 0, '1')
		chatDecision(t, p, Read, 1, '2')
		g := chatDecision(t, p, Collect, 2, '3')
		done, err := p.Acquire(t.Context(), Access{Grant: g.ID, Action: Collect, Source: "chat", Collection: "offline", Record: sample})
		if err != nil {
			t.Fatal(err)
		}
		done()
		s, _ := p.Status()
		if err := p.BindChatSeal(g.ID, sample, s.Head, variant); err != nil {
			t.Fatal(err)
		}
		if p.ReceiveChatConfirmation(g.ID, variant, variant) == nil || p.ReceiveChatConfirmation(g.ID, sample, sample) == nil {
			t.Fatal("确认跨会话或换票据")
		}
		if stale {
			chatDecision(t, p, Collect, 3, '4')
		}
		if err := p.ReceiveChatConfirmation(g.ID, sample, variant); (err == nil) == stale {
			t.Fatal("确认必须复核策略修订", err)
		}
		if p.ReceiveChatConfirmation(g.ID, sample, variant) == nil {
			t.Fatal("确认不能重领正文")
		}
	}
}
