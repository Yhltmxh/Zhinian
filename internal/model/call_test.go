package model

import (
	"context"
	"errors"
	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func offlineCase(t *testing.T, d *local.Data) (*policy.Policy, Request) {
	t.Helper()
	// Windows 在当前用户缓存区另取库锁。合成主库的锁也须随独立副本清理。
	t.Setenv("LOCALAPPDATA", t.TempDir())
	ctx := t.Context()
	p := policy.New(d)
	head := func() policy.Head {
		h, err := p.Head()
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	grant := func(src, kind, record, key string) policy.Access {
		h := head()
		r, _, err := p.Decide(ctx, policy.LocalCommand{ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, Action: policy.Read, Source: src, Collection: kind, Records: []string{record}, RequestKey: strings.Repeat(key, 32)})
		if err != nil {
			t.Fatal(err)
		}
		return policy.Access{Action: policy.Read, Source: src, Collection: kind, Record: record, Grant: r.ID}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "NOT_FILENAME.md"), []byte("---\ntitle: 重庆银行接口联调\ntags: [PostgreSQL, NOT_TAG]\n---\nNOT_BODY"), 0600); err != nil {
		t.Fatal(err)
	}
	vault, err := d.OpenVault(dir)
	if err != nil {
		t.Fatal(err)
	}
	list, err := vault.Markdown(ctx)
	if err != nil || len(list.Files) != 1 {
		t.Fatal(err)
	}
	f := list.Files[0]
	pin, _, err := vault.PinMarkdown(ctx, f.Path, f.Base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := pin.Close(); err != nil {
			t.Error(err)
		}
	})
	q := Request{Recipient: Recipient{Revision: 1, Profile: sampleProfile()}, Template: policy.FixedWordTemplate("词典", "dictionary.suggest", "1", "只看两个字段"), Fields: []policy.Fragment{{Ref: "s1", Field: "title", Text: "重庆银行接口联调"}, {Ref: "s2", Field: "tag", Text: "PostgreSQL"}}}
	q.Proof, err = policy.ProveNote(pin, grant("markdown", "vault", vault.Identity(), "1"), []policy.NotePart{
		{Read: grant("ime-note", "title", id("a"), "2"), Version: id("c"), Text: q.Fields[0].Text},
		{Read: grant("ime-note", "tag", id("b"), "3"), Version: id("d"), Text: q.Fields[1].Text},
	})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := q.Proof.Bind(q.Fields, q.Template, q.Recipient.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	h := head()
	ticket, _, err := p.PreviewWords(ctx, h, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("4", 32)
	r, _, err := p.ApproveOffline(ctx, policy.LocalCommand{ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, Action: policy.Offline, RequestKey: key}, plan, plan.Digest(), ticket)
	if err != nil {
		t.Fatal(err)
	}
	q.Approval, q.Job = r.ID, policy.OfflineJob(h.Identity, key)
	return p, q
}

func TestCallExactPayloadAndLateReceipt(t *testing.T) {
	d := open(t, t.TempDir())
	p, q := offlineCase(t, d)
	ctx := t.Context()
	const content = "ONLY_OFFLINE_FIXTURE"
	var late func(string) error
	transfers, receipts := 0, 0
	var send Transfer = func(r Recipient, body string, usage func(string) error) func(context.Context) Reply {
		transfers++
		if r != q.Recipient || body != `{"template":{"purpose":"词典","step":"dictionary.suggest","version":"1","instruction":"只看两个字段"},"fields":[{"ref":"s1","field":"title","text":"重庆银行接口联调"},{"ref":"s2","field":"tag","text":"PostgreSQL"}]}` {
			t.Error("接收方或实收字节超出批准")
		}
		late = usage
		return func(context.Context) Reply {
			receipts++
			if _, err := p.Status(); err != nil {
				t.Error(err)
			}
			return Reply{Content: content, Finish: "stop", Usage: `{"prompt_tokens":120,"cost":"NOT_PRICE"}`}
		}
	}
	wait, err := Call(ctx, d, p, q, send)
	if err != nil || transfers != 1 || receipts != 0 {
		t.Fatal("同步接管失败", err)
	}
	got, err := wait(ctx)
	if err != nil || got.State != "received" || !got.Matches(content) || got.Matches("错误") {
		t.Fatal("回执不符", err)
	}
	if _, err := wait(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = Call(ctx, d, p, q, send); err == nil {
		t.Fatal("重交再次派发")
	}
	for range 2 {
		if err = late(`{"completion_tokens":30}`); err != nil {
			t.Fatal(err)
		}
	}
	report, err := UsageReport(ctx, d)
	if err != nil || transfers != 1 || receipts != 1 || report.All.Total.Known != "150" || report.All.Count != 1 || report.All.Uncertain != 0 || report.Tasks[0].Started.IsZero() {
		t.Fatal("重交重放或用量不符", err)
	}
	a, err := d.ReadSnapshot("attempts", attemptID(q.Job))
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{content, "NOT_", "重庆银行", "PostgreSQL", "只看两个字段", "cost"} {
		if strings.Contains(string(a.Body), marker) {
			t.Fatal("记录包含原文或平台字段")
		}
	}
}

func TestCallRejectChangedInput(t *testing.T) {
	d := open(t, t.TempDir())
	p, q := offlineCase(t, d)
	var send Transfer = func(Recipient, string, func(string) error) func(context.Context) Reply {
		t.Fatal("未核实原件即接管")
		return nil
	}
	for i, change := range []func(*Request){
		func(q *Request) { q.Job = id("8") }, func(q *Request) { q.Approval = "G" + id("8") },
		func(q *Request) { q.Fields[0].Text += "NOT_BODY" }, func(q *Request) { q.Fields[0].Ref = "s2" },
		func(q *Request) { q.Fields = q.Fields[:1] }, func(q *Request) { q.Fields[0], q.Fields[1] = q.Fields[1], q.Fields[0] },
		func(q *Request) { q.Template.Instruction += "其他" }, func(q *Request) { q.Template = policy.FixedWordTemplate("词典", "dictionary.suggest", "2", "其他") },
		func(q *Request) { q.Recipient.Profile.Name = "other" }, func(q *Request) { q.Recipient.Revision++ },
		func(q *Request) { q.Recipient.Profile.OutputTokens++ },
	} {
		bad := q
		bad.Fields = append([]policy.Fragment{}, q.Fields...)
		change(&bad)
		if _, err := Call(t.Context(), d, p, bad, send); err == nil {
			t.Errorf("误接第 %d 项", i)
		}
	}
	if _, err := Call(t.Context(), open(t, t.TempDir()), p, q, send); err == nil {
		t.Fatal("跨实例借许可")
	}
	if ids, _ := d.SnapshotIDs("attempts"); len(ids) != 0 {
		t.Fatal("伪造请求登记了尝试")
	}
}

func TestCallRevocationBeforeHandoff(t *testing.T) {
	for _, stop := range []bool{true, false} {
		d := open(t, t.TempDir())
		p, q := offlineCase(t, d)
		ctx, cancel := context.WithCancel(t.Context())
		var send Transfer = func(Recipient, string, func(string) error) func(context.Context) Reply {
			t.Fatal("撤销或取消后仍接管")
			return nil
		}
		_, err := call(ctx, d, p, q, send, func(stage string) {
			if stage != sending {
				return
			}
			if stop {
				cancel()
				return
			}
			h, err := p.Head()
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = p.Decide(ctx, policy.LocalCommand{Action: policy.Revoke, Grant: q.Approval, ExpectedRevision: h.Revision, ExpectedIdentity: h.Identity, RequestKey: strings.Repeat("5", 32)})
			if err != nil {
				t.Fatal(err)
			}
		})
		cancel()
		if !errors.Is(err, context.Canceled) && !errors.Is(err, policy.ErrDenied) {
			t.Fatal("撤销未拒绝", err)
		}
		r, err := UsageReport(t.Context(), d)
		if err != nil || len(r.Tasks) != 1 || r.Tasks[0].State != "not_sent" || r.All.Count != 0 {
			t.Fatal("有未发证据却计入用量", err)
		}
	}
}

func TestOfflineUsageBeforePrimaryResponse(t *testing.T) {
	for _, finish := range []string{"timeout", "stop"} {
		d := open(t, t.TempDir())
		p, q := offlineCase(t, d)
		wait, err := Call(t.Context(), d, p, q, Transfer(func(_ Recipient, _ string, usage func(string) error) func(context.Context) Reply {
			return func(context.Context) Reply {
				if err := usage(`{"total_tokens":40}`); err != nil {
					t.Error("主回执落盘前漏计", err)
				}
				v, err := UsageReport(t.Context(), d)
				if err != nil || v.All.Total.Known != "40" || v.All.Uncertain != 1 {
					t.Error("用量先到不能推断送达", err)
				}
				return Reply{Finish: finish, Content: "fixed", Usage: `{"prompt_tokens":30}`}
			}
		}))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := wait(t.Context()); err != nil {
			t.Fatal(err)
		}
		r, err := UsageReport(t.Context(), d)
		if err != nil || r.All.Count != 1 || r.All.Total.Known != "40" || r.All.Input.Known != "30" || r.All.Output.Missing != 1 {
			t.Error("主回执覆盖先到的用量", err)
		}
	}
}
