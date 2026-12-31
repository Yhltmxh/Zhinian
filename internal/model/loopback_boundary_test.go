package model

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func TestLoopbackDoesNotForwardUnselectedHistory(t *testing.T) {
	r := newReceiver(t, fakeResponse(t, "未提供上文", ""))
	d := open(t, t.TempDir())
	p, all := threePurposes(t, d, r)
	base := all[0]
	// 甲的上轮未勾选，乙的完整问答即使伪造成已完成也不属于甲。
	foreign := id("2")
	h, _ := p.Head()
	store, _, e := p.Decide(t.Context(), policy.LocalCommand{Action: policy.Store, Source: "chat", Collection: "offline", Records: []string{foreign}, ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, RequestKey: strings.Repeat("5", 32)})
	if e != nil {
		t.Fatal(e)
	}
	mine := chat.Record{Session: base.Dialogue.Session, Turn: chat.Turn{Job: id("d"), Input: chat.Input{Question: trialQuestion}}}
	other := chat.Record{Session: foreign, Turn: chat.Turn{Job: id("e"), Input: chat.Input{Question: "SESSION_B_ONLY"}}}
	for i, turn := range []chat.Record{mine, other} {
		permit := []string{base.Dialogue.Store, store.ID}[i]
		if e := turn.Save(t.Context(), d, p, permit); e != nil {
			t.Fatal(e)
		}
		turn.Answer = "收到"
		if e := turn.Save(t.Context(), d, p, permit); e != nil {
			t.Fatal(e)
		}
	}
	mix := chat.Input{Question: followQuestion, History: []string{other.Job}}
	if _, e := chat.Compose(t.Context(), d, p, *base.Dialogue, mix, []string{mine.Job, other.Job}, 7680); e == nil {
		t.Fatal("未绑定会话乙的问答")
	}
	r.counts(t, 0)
	excluded := trialChat(t, d, p, base, policy.Ask, followQuestion, nil, mine.Job)
	q, body := approveTrial(t, p, excluded, "8")
	if len(q.Dialogue.Messages) != 2 || q.Dialogue.Messages[1].Content != followQuestion || strings.Contains(body, trialQuestion) {
		t.Fatal("移除上文后仍包含第一问")
	}
	a := trialDelivery(t, d, p, r, q, body, 1)
	if a.State != received || a.Response != "未提供上文" {
		t.Fatal("单句核对失败")
	}
}

func TestLoopbackRejectsSubstitutionBeforeHandoff(t *testing.T) {
	ctx := t.Context()
	d := open(t, t.TempDir())
	r := newReceiver(t)
	p, all := threePurposes(t, d, r)
	base := all[0]
	x := base.Dialogue
	h1 := id("a")
	in := chat.Record{Session: x.Session, Turn: chat.Turn{Job: h1, Input: chat.Input{Question: trialQuestion}}}
	if e := in.Save(ctx, d, p, x.Store); e != nil {
		t.Fatal(e)
	}
	in.Answer = "收到"
	if e := in.Save(ctx, d, p, x.Store); e != nil {
		t.Fatal(e)
	}
	all[0] = trialChat(t, d, p, base, policy.Ask, followQuestion, []string{h1}, in.Job)
	for i, q := range all {
		all[i], _ = approveTrial(t, p, q, []string{"8", "9", "c"}[i])
	}
	deny := func(q Request) {
		t.Helper()
		if _, e := Call(ctx, d, p, q, r); e == nil {
			t.Fatal("更换了已批准的范围仍然接管")
		}
		r.counts(t, 0)
	}
	for i, q := range all {
		for j, other := range all {
			if i == j {
				continue
			}
			copy := q
			copy.Job, copy.Approval = other.Job, other.Approval
			deny(copy)
		}
		offline := q
		offline.loopback = false
		deny(offline)
		if i == 0 {
			fixed, _ := approveTrial(t, p, offline, "d")
			fixed.loopback = true
			deny(fixed)
		}
		wrong := q
		wrong.Recipient.Profile.Account = "another"
		deny(wrong)
		wrong = q
		wrong.Recipient.Profile.OutputTokens++
		deny(wrong)
		wrong = q
		wrong.Recipient.Profile.Endpoint = isolatedURL
		if wrong.Recipient.Profile.Endpoint == r.endpoint {
			wrong.Recipient.Profile.Endpoint = "https://127.0.0.1:31827/v1/chat/completions"
		}
		deny(wrong)
	}
	for _, mutate := range []func(*policy.Dialogue){
		func(v *policy.Dialogue) { v.Version = id("e") },
		func(v *policy.Dialogue) { v.Session = id("f") },
		func(v *policy.Dialogue) { v.Template = "intent-v1" },
		func(v *policy.Dialogue) { v.Messages[0].Content += "新指令" },
		func(v *policy.Dialogue) { v.Messages[1].Role = "assistant" },
		func(v *policy.Dialogue) {
			v.Messages[1].Content, v.Messages[3].Content = v.Messages[3].Content, v.Messages[1].Content
		},
		func(v *policy.Dialogue) { v.Messages[2].Content = "SESSION_B_ONLY" },
		func(v *policy.Dialogue) { v.Messages[2].Content = "LOCAL_CHANGE_ONLY" },
		func(v *policy.Dialogue) { v.History[0] = id("e") },
		func(v *policy.Dialogue) { v.History = nil; v.Messages = []policy.Message{v.Messages[0], v.Messages[3]} },
		func(v *policy.Dialogue) { v.Step = policy.Understand; v.Template = "intent-v1" },
	} {
		q := all[0]
		v := *q.Dialogue
		v.Messages = slices.Clone(v.Messages)
		v.History = slices.Clone(v.History)
		mutate(&v)
		q.Dialogue = &v
		deny(q)
	}
	mix := all[1]
	mix.Fields = all[2].Fields
	deny(mix)
	mix = all[1]
	v := *mix.Dialogue
	v.Messages = slices.Clone(v.Messages)
	v.Messages[1].Content += "WORD_TABLE_ONLY"
	mix.Dialogue = &v
	deny(mix)
	for _, change := range []func(*Request){
		func(q *Request) { q.Fields[0].Ref = "s2" },
		func(q *Request) { q.Fields[1].Text += "NOT_BODY" },
		func(q *Request) {
			q.Fields = append(q.Fields, policy.Fragment{Field: "tag", Ref: "s3", Text: "NOT_TAG"})
		},
		func(q *Request) { q.Template.Instruction += "更换模板" },
		func(q *Request) { q.Dialogue = all[0].Dialogue },
		func(q *Request) { q.Fields[0], q.Fields[1] = q.Fields[1], q.Fields[0] },
	} {
		q := all[2]
		q.Fields = slices.Clone(q.Fields)
		change(&q)
		deny(q)
	}
	if ids, e := d.SnapshotIDs("attempts"); e != nil || len(ids) != 0 {
		t.Fatal("无效范围登记了尝试", e)
	}
}

func TestLoopbackRevokeAtHandoff(t *testing.T) {
	for i, name := range []string{"ask", "intent", "note"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			r := newReceiver(t)
			d := open(t, t.TempDir())
			p, all := threePurposes(t, d, r)
			q, _ := approveTrial(t, p, all[i], "8")
			if _, e := call(ctx, d, p, q, r, func(phase string) {
				if phase != sending {
					return
				}
				h, _ := p.Head()
				grant := q.Approval
				if i == 0 {
					grant = q.Dialogue.Read
				}
				if _, _, err := p.Decide(ctx, policy.LocalCommand{ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, RequestKey: strings.Repeat("e", 32), Action: policy.Revoke, Grant: grant}); err != nil {
					t.Fatal(err)
				}
			}); e == nil {
				t.Fatal("发送意图落盘后撤权，仍然接管")
			}
			r.counts(t, 0)
			a, e := readAttempt(d, attemptID(q.Job))
			if e != nil || a.State != notSent || a.Tokens != nil {
				t.Fatal("未发证据不完整", e)
			}
		})
	}
}

func TestLoopbackFailuresDoNotRetry(t *testing.T) {
	const untrusted = `{"error":"SECRET_ERROR_ONLY","cost":5}`
	tools := strings.Replace(plainResponse, `"content":"收到"`, `"content":"SECRET_ERROR_ONLY","tool_calls":[{"type":"function","function":{"name":"modify"}}]`, 1)
	for i, kind := range []string{"ask", "intent", "words"} {
		for _, sample := range []struct {
			name   string
			script responseScript
			state  string
		}{
			{"denied", responseScript{status: 403, raw: untrusted}, rejected},
			{"limit", responseScript{status: 429, raw: untrusted}, limited},
			{"redirect", responseScript{status: 307, raw: plainResponse}, unknown},
			{"disconnect", responseScript{disconnect: true}, unknown},
			{"truncated", responseScript{status: 200, raw: plainResponse, truncated: true}, unknown},
			{"malformed", responseScript{status: 200, raw: plainResponse + "{}"}, invalid},
			{"length", responseScript{status: 200, raw: strings.Replace(plainResponse, "stop", "length", 1)}, invalid},
			{"tool", responseScript{status: 200, raw: tools}, invalid},
			{"large", responseScript{status: 200, raw: strings.Repeat("a", maxCompletion+1)}, invalid},
		} {
			t.Run(kind+"/"+sample.name, func(t *testing.T) {
				r := newReceiver(t, sample.script)
				path := t.TempDir()
				var q Request
				var a attempt
				withModelData(t, path, func(d *local.Data) {
					p, all := threePurposes(t, d, r)
					var body string
					q, body = approveTrial(t, p, all[i], "8")
					a = trialDelivery(t, d, p, r, q, body, 1)
					if a.State != sample.state || a.Response != "" || a.Answer != "" {
						t.Fatal("异常回执被当作可用回答", a.State)
					}
					report, e := UsageReport(t.Context(), d)
					if e != nil || report.All.Count != 1 || sample.name == "tool" && report.All.Total.Known != "150" {
						t.Fatal("未知或异常用量未归属原尝试", e)
					}
					if a.State == unknown {
						other := q
						other.Recipient.Profile.Account = "other"
						other.Recipient.Profile.Name = "changed"
						other, _ = approveTrial(t, p, other, "9")
						if _, e := Call(t.Context(), d, p, other, r); !errors.Is(e, ErrPending) {
							t.Fatal("换模型重发未决内容", e)
						}
					}
				})
				withModelData(t, path, func(d *local.Data) {
					v, e := Recover(d, q.Job, q.Approval, a.Intent.Result)
					if e != nil || v.State != a.State || v.Matches("") {
						t.Fatal("重启改变了送达证据", e)
					}
					if a.State == unknown {
						// 重启后仅做盘点。另用不存在的合成主机与进程内替身核对跨服务、跨模式阻塞。
						q.loopback = false
						q.Recipient.Profile.Endpoint = "https://second.example.invalid/v1/chat/completions"
						q.Recipient.Profile.Name = "new"
						if q.Recipient.service() == a.Intent.Service {
							t.Fatal("没有切换服务")
						}
						prev, e := q.Previous(t.Context(), d)
						if e != nil || !prev.Pending {
							t.Fatal("重启换服务后绕过未决检查", e)
						}
					}
					r.counts(t, 1)
				})
				checkPrivateTrial(t, path, r.credential, "SECRET_ERROR_ONLY", "NOT_BODY", trialQuestion, intentQuestion, "重庆银行", "PostgreSQL", "tool_calls")
			})
		}
	}
}

func checkPrivateTrial(t *testing.T, root string, forbidden ...string) {
	t.Helper()
	checkTrialDir(t, filepath.Join(root, "private"), forbidden...)
}

func checkTrialDir(t *testing.T, root string, forbidden ...string) {
	t.Helper()
	e := filepath.WalkDir(root, func(path string, item os.DirEntry, err error) error {
		if err != nil || item.IsDir() {
			return err
		}
		b, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		for _, mark := range forbidden {
			if strings.Contains(string(b), mark) {
				t.Fatal("合成标记进入无权保留的私有记录")
			}
		}
		return nil
	})
	if e != nil {
		t.Fatal("隔离记录未能逐个核查")
	}
}

func TestLoopbackStoppedBeforeDelivery(t *testing.T) {
	d := open(t, t.TempDir())
	r := newReceiver(t)
	p, all := threePurposes(t, d, r)
	q, _ := approveTrial(t, p, all[0], "8")
	wait, e := Call(t.Context(), d, p, q, r)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	outcome, e := wait(ctx)
	if e != nil || outcome.State != unknown || r.handoffs.Load() != 1 || r.arrived.Load() != 0 {
		t.Fatal("接管后取消不得当作未发", e)
	}
	raw, _ := json.Marshal(outcome)
	if strings.Contains(string(raw), trialQuestion) || strings.Contains(string(raw), r.credential) {
		t.Fatal("传输状态含请求内容")
	}
}

func TestLoopbackTransportMustMatchBeforeLedger(t *testing.T) {
	d := open(t, t.TempDir())
	r := newReceiver(t)
	other := newReceiver(t)
	p, all := threePurposes(t, d, r)
	q, _ := approveTrial(t, p, all[0], "8")
	fixed := all[0]
	fixed.loopback = false
	fixed, _ = approveTrial(t, p, fixed, "9")
	if _, e := Call(t.Context(), d, p, fixed, r); e == nil {
		t.Error("不改参数，直接将固定回答的批准交给协议端")
	}
	if _, e := Call(t.Context(), d, p, q, Fixed("收到")); e == nil {
		t.Error("协议批准被当作进程内固定回答")
	}
	if _, e := Call(t.Context(), d, p, q, other); e == nil {
		t.Error("批准的端点与实际接收端不同")
	}
	r.counts(t, 0)
	other.counts(t, 0)
	if ids, e := d.SnapshotIDs("attempts"); e != nil || len(ids) != 0 {
		t.Fatal("传输方式不符仍登记了尝试")
	}
}

func TestLoopbackExplicitRefusalWithUsage(t *testing.T) {
	for _, sample := range []struct {
		name   string
		status int
		body   string
		total  int64
	}{
		{"denied", 403, `{"model":"sample-1","error":{"message":"SECRET_ERROR_ONLY"},"usage":{"total_tokens":5,"cost":70}}`, 5},
		{"limited", 429, `{"model":"sample-1","error":{"message":"SECRET_ERROR_ONLY"},"usage":{"total_tokens":0}}`, 0},
		{"mismatch", 403, `{"model":"other","error":{},"usage":{"total_tokens":18}}`, -1},
		{"invalid", 403, `{"model":"sample-1","error":{},"usage":{"total_tokens":1.2}}`, -1},
		{"missing", 429, `{"model":"sample-1","error":{}}`, -1},
		{"nomodel", 403, `{"error":{},"usage":{"total_tokens":5}}`, -1},
	} {
		t.Run(sample.name, func(t *testing.T) {
			root := t.TempDir()
			d := open(t, root)
			r := newReceiver(t, responseScript{status: sample.status, raw: sample.body})
			p, all := threePurposes(t, d, r)
			q, body := approveTrial(t, p, all[0], "8")
			a := trialDelivery(t, d, p, r, q, body, 1)
			if a.Response != "" || a.Answer != "" || a.usage().counts().Total != sample.total || sample.status == 429 && a.State != limited || sample.status == 403 && a.State != rejected {
				t.Fatal("拒绝或限流用量不符")
			}
			checkPrivateTrial(t, root, "SECRET_ERROR_ONLY", r.credential, `"cost"`)
		})
	}
}

func TestLoopbackNoteResultIncludesTemplateVersion(t *testing.T) {
	d := open(t, t.TempDir())
	_, all := threePurposes(t, d, newReceiver(t))
	a, b := all[2], all[2]
	b.Template = policy.FixedWordTemplate(a.Template.Purpose, a.Template.Step, "2", a.Template.Instruction)
	x, e := a.ResultKey()
	y, f := b.ResultKey()
	if e != nil || f != nil || x == y {
		t.Fatal("模板已换版，不能沿用旧的候选结果")
	}
}

func TestLoopbackReceiptAfterRevoke(t *testing.T) {
	for _, revocation := range []string{"store", "read", "dispatch"} {
		t.Run(revocation, func(t *testing.T) {
			root := t.TempDir()
			d := open(t, root)
			r := newReceiver(t, fakeResponse(t, "RECEIPT_BODY_ONLY", `{"total_tokens":7}`))
			p, all := threePurposes(t, d, r)
			q, _ := approveTrial(t, p, all[0], "8")
			wait, e := Call(t.Context(), d, p, q, r)
			if e != nil {
				t.Fatal(e)
			}
			grant := map[string]string{"store": q.Dialogue.Store, "read": q.Dialogue.Read, "dispatch": q.Approval}[revocation]
			h, _ := p.Head()
			if _, _, e = p.Decide(t.Context(), policy.LocalCommand{Action: policy.Revoke, Grant: grant, ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, RequestKey: strings.Repeat("c", 32)}); e != nil {
				t.Fatal(e)
			}
			v, e := wait(t.Context())
			if e != nil {
				t.Fatal(e)
			}
			r.counts(t, 1)
			a, e := readAttempt(d, attemptID(q.Job))
			if e != nil || a.usage().counts().Total != 7 {
				t.Fatal("撤权也要保留可归属的用量")
			}
			if revocation == "dispatch" {
				if !v.Matches("RECEIPT_BODY_ONLY") {
					t.Fatal("撤销后续派发不能抹掉已接管的送达事实")
				}
			} else {
				if a.Response != "" || v.State != invalid {
					t.Fatal("原保存权失效后暂存了回执")
				}
				checkPrivateTrial(t, root, "RECEIPT_BODY_ONLY")
			}
		})
	}
}

func TestLoopbackRejectErasesBothResponseSlots(t *testing.T) {
	path := t.TempDir()
	d := open(t, path)
	r := newReceiver(t, fakeResponse(t, "REJECT_ONLY", `{"total_tokens":7}`))
	p, all := threePurposes(t, d, r)
	q, body := approveTrial(t, p, all[1], "8")
	a := trialDelivery(t, d, p, r, q, body, 1)
	if _, e := chat.VerifyIntent(intentQuestion, a.Response); e == nil {
		t.Fatal("意图不应通过")
	}
	for range 2 {
		if e := Reject(d, q.Job, q.Approval, a.Intent.Result); e != nil {
			t.Fatal(e)
		}
	}
	if v, e := readAttempt(d, a.ID); e != nil || v.State != invalid || v.usage().counts().Total != 7 {
		t.Fatal("清理影响了用量")
	}
	checkPrivateTrial(t, path, "REJECT_ONLY")
}

// 只完成清理的第一次提交就关掉实例。重开时即使收到迟到用量，也不能恢复已清理的回答。
func TestLoopbackRecoverInterruptedResponseRemoval(t *testing.T) {
	path := t.TempDir()
	r := newReceiver(t, fakeResponse(t, "RESPONSE_ONLY", ""))
	var prior attempt
	withModelData(t, path, func(d *local.Data) {
		p, all := threePurposes(t, d, r)
		q, body := approveTrial(t, p, all[0], "8")
		prior = trialDelivery(t, d, p, r, q, body, 1)
		clearing := prior
		clearing.Response, clearing.Removal = "", "clearing"
		lock := d.CommitLock()
		lock.Lock()
		_, e := writeAttempt(d, clearing)
		lock.Unlock()
		if e != nil {
			t.Fatal(e)
		}
	})
	withModelData(t, path, func(d *local.Data) {
		c := prior.Intent
		v, e := Recover(d, c.Job, c.Approval, c.Result)
		if e != nil || !v.Matches(prior.Response) {
			t.Fatal("清理后丢失回执", e)
		}
		checkPrivateTrial(t, path, prior.Response, r.credential)
		if e = supplement(d, c, []byte(`{"total_tokens":40}`)); e != nil {
			t.Fatal(e)
		}
		a, e := readAttempt(d, prior.ID)
		if e != nil || a.State != received || a.Removal != "cleared" || a.Response != "" || a.usage().Total != 40 {
			t.Fatal("补报恢复了正文或丢了用量", e)
		}
		r.counts(t, 1)
	})
}

// 锁外才真正等待网络。接管后换掉当前接收端配置，也只能向本次批准的合成接收端交付。
func TestLoopbackFreezesDestinationOnHandoff(t *testing.T) {
	ctx := t.Context()
	first := newReceiver(t, fakeResponse(t, "收到", ""))
	other := newReceiver(t, fakeResponse(t, "来自别处", ""))
	d := open(t, t.TempDir())
	p, all := threePurposes(t, d, first)
	q, _ := approveTrial(t, p, all[0], "8")
	wait, e := Call(ctx, d, p, q, first)
	if e != nil {
		t.Fatal(e)
	}
	first.endpoint, first.credential, first.transport = other.endpoint, other.credential, other.transport
	got, e := wait(ctx)
	other.counts(t, 0)
	first.counts(t, 1)
	if e != nil || got.State != received {
		t.Fatal("接管后更换了本次传输", e)
	}
}
