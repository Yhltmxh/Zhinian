package model

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/distill"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func TestReadResponseRequiresOriginalPlan(t *testing.T) {
	for i, step := range []string{"ask", "intent", "suggest"} {
		t.Run(step, func(t *testing.T) {
			d := open(t, t.TempDir())
			tr := testTrial(t, nil)
			p, qs := deepRequests(t, d, tr.Trial)
			q, _ := approveDeep(t, p, qs[i], "9")
			ctx := t.Context()
			check := func(p *policy.Policy, req Request, allowed bool) {
				t.Helper()
				answer, _, err := ReadResponse(ctx, d, p, req)
				if allowed && (err != nil || answer != "只交付此答") || !allowed && (err == nil || answer != "") {
					t.Fatal("暂存许可或正文不符", err)
				}
			}
			check(p, q, false)
			wait, err := Call(ctx, d, p, q, tr.Trial)
			if err != nil {
				t.Fatal(err)
			}
			check(p, q, false)
			if _, err = wait(ctx); err != nil {
				t.Fatal(err)
			}
			check(p, q, true)
			check(policy.New(d), q, true)
			changed := q
			changed.Recipient.Revision++
			check(p, changed, false)
			changed = q
			changed.Job = id("a")
			check(p, changed, false)
			changed = q
			changed.Approval = policy.ResponseGrant(q.Approval)
			check(p, changed, false)
			changed = qs[(i+1)%len(qs)]
			changed.Job, changed.Approval = q.Job, q.Approval
			check(p, changed, false)
			revoke := func(grant, key string) {
				h, err := p.Head()
				if err != nil {
					t.Fatal(err)
				}
				if _, _, err = p.Decide(ctx, policy.LocalCommand{RequestKey: strings.Repeat(key, 32), ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, Action: policy.Revoke, Grant: grant}); err != nil {
					t.Fatal(err)
				}
			}
			revoke(q.Approval, "e")
			check(p, q, true)
			revoke(policy.ResponseGrant(q.Approval), "f")
			check(p, q, false)
			check(policy.New(d), q, false)
			tr.counts(t, 1)
		})
	}
}

func TestStagedAnswerRecheckedAtCommit(t *testing.T) {
	for _, stop := range []string{"save", "release", "revoke", "replace", "cancel"} {
		t.Run(stop, func(t *testing.T) {
			d := open(t, t.TempDir())
			tr := testTrial(t, nil)
			p, qs := deepRequests(t, d, tr.Trial)
			q, _ := approveDeep(t, p, qs[0], "9")
			ctx := t.Context()
			dialog := q.Dialogue
			msg := chat.Record{Session: dialog.Session, Turn: chat.Turn{Job: q.Job, Input: chat.Input{Question: "独立问句"}}}
			if err := msg.Save(ctx, d, p, dialog.Store); err != nil {
				t.Fatal(err)
			}
			wait, err := Call(ctx, d, p, q, tr.Trial)
			if err != nil {
				t.Fatal(err)
			}
			out, err := wait(ctx)
			if err != nil {
				t.Fatal(err)
			}
			raw, stage, err := ReadResponse(ctx, d, p, q)
			if err != nil {
				t.Fatal(err)
			}
			msg.Answer = raw
			if err = msg.Save(ctx, d, p, dialog.Store); err == nil {
				t.Fatal("绕过隔离暂存许可写入回答")
			}
			work, cancel := context.WithCancel(ctx)
			defer cancel()
			switch stop {
			case "release":
				if err = ClearResponse(d, q.Job, q.Approval, out); err != nil {
					t.Fatal(err)
				}
			case "revoke":
				h, e := p.Head()
				if e != nil {
					t.Fatal(e)
				}
				if _, _, err = p.Decide(ctx, policy.LocalCommand{RequestKey: strings.Repeat("e", 32), ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, Action: policy.Revoke, Grant: policy.ResponseGrant(q.Approval)}); err != nil {
					t.Fatal(err)
				}
			case "replace":
				msg.Answer += "追加"
			case "cancel":
				cancel()
			}
			err = msg.SaveStaged(work, d, p, dialog.Store, stage)
			if (err == nil) != (stop == "save") {
				t.Fatal("保存前未按原回答、许可和取消决定复核", err)
			}
			got, e := chat.Load(ctx, d, p, dialog.Read, dialog.Session, q.Job)
			if e != nil || stop == "save" && !out.Matches(got.Answer) || stop != "save" && got.Answer != "" {
				t.Fatal("错误保存了回答", e)
			}
			tr.counts(t, 1)
		})
	}
}

type stagedPin struct{}

func (stagedPin) Valid() bool { return true }

func TestStagedWordRechecksContentAtCommit(t *testing.T) {
	for _, change := range []string{"original", "text", "evidence", "result", "job", "answer", "release"} {
		t.Run(change, func(t *testing.T) {
			d := open(t, t.TempDir())
			tr := testTrial(t, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, strings.Replace(deepResponse, `"只交付此答"`, `"{\"candidates\":[{\"ref\":\"s1\",\"kind\":\"word\",\"text\":\"重庆银行\",\"code\":\"\"}]}"`, 1))
			})
			p, qs := deepRequests(t, d, tr.Trial)
			req, _ := approveDeep(t, p, qs[2], "9")
			ctx := t.Context()
			wait, err := Call(ctx, d, p, req, tr.Trial)
			if err != nil {
				t.Fatal(err)
			}
			out, err := wait(ctx)
			if err != nil {
				t.Fatal(err)
			}
			raw, stage, err := ReadResponse(ctx, d, p, req)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := req.Plan()
			if err != nil {
				t.Fatal(err)
			}
			fields := []distill.WordInput{}
			for i, f := range req.Fields {
				fields = append(fields, distill.WordInput{Field: f.Field, Text: f.Text, Evidence: plan.Evidence()[i]})
			}
			attempt := distill.WordAttempt{Result: out.Result, Job: req.Job}
			switch change {
			case "text":
				fields[0].Text = "重庆银行伪造标题"
			case "evidence":
				fields[1].Evidence = id("1")
			case "result":
				attempt.Result = id("2")
			case "job":
				attempt.Job = id("8")
			case "answer":
				raw += " "
			case "release":
				if err = ClearResponse(d, req.Job, req.Approval, out); err != nil {
					t.Fatal(err)
				}
			}
			batch, err := distill.ExtractWordObject(fields, []byte(raw), attempt, stage)
			if err != nil {
				t.Fatal(err)
			}
			h, err := p.Head()
			if err != nil {
				t.Fatal(err)
			}
			cmd := policy.LocalCommand{RequestKey: strings.Repeat("e", 32), ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, Action: policy.Store, Source: "ime-result", Collection: "offline", WordInput: id("c"), Records: []string{batch.Record()}}
			g, _, err := p.Decide(ctx, cmd)
			if err != nil {
				t.Fatal(err)
			}
			err = batch.Save(ctx, d, p, cmd, g.ID, stagedPin{})
			saved, e := batch.Saved(d)
			if e != nil || saved != (change == "original") || (err == nil) != saved {
				t.Fatal("建议提交没有绑定实际来源与原回答", err, e)
			}
			tr.counts(t, 1)
		})
	}
}
