package model

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/distill"
	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

type localTrial struct {
	*Trial
	arrived atomic.Int64
	bodies  chan string
}

func testTrial(t *testing.T, handler func(http.ResponseWriter, *http.Request)) *localTrial {
	t.Helper()
	r := &localTrial{bodies: make(chan string, 10)}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		r.arrived.Add(1)
		if q.Method != "POST" || q.RequestURI != "/chat/completions" || q.TLS == nil || !strings.HasPrefix(q.Host, "127.0.0.1:") || q.Header.Get("Content-Type") != "application/json" || !strings.HasPrefix(q.Header.Get("Authorization"), "Bearer ZHINIAN-OFFLINE-") || q.Header.Get("Referer") != "" || q.Header.Get("Cookie") != "" {
			t.Error("接收端收到未核对的地址、凭据或转发头")
			w.WriteHeader(400)
			return
		}
		raw, err := io.ReadAll(io.LimitReader(q.Body, 256<<10+1))
		if err != nil || len(raw) > 256<<10 || strings.Contains(string(raw), "OFFLINE-") {
			t.Error("本机接收端收到不合规正文")
			return
		}
		r.bodies <- string(raw)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-Id", "trial-request-1")
		if handler != nil {
			handler(w, q)
			return
		}
		_, _ = io.WriteString(w, "\n  \n"+deepResponse)
	}))
	t.Cleanup(srv.Close)
	var err error
	r.Trial, err = NewTrial(srv)
	if err != nil || r.Trial == nil || r.Target() == "" {
		t.Fatal("无法装配本机 HTTPS 测试传输", err)
	}
	return r
}

func deepRequests(t *testing.T, d *local.Data, trial *Trial) (*policy.Policy, []Request) {
	t.Helper()
	c := Change{RequestKey: strings.Repeat("1", 32), Profiles: Profiles{Global: deepProfile()}}
	if _, err := Save(t.Context(), d, c); err != nil {
		t.Fatal(err)
	}
	if _, err := SetKey(t.Context(), d, KeyChange{Revision: 1, Slot: "global", Action: "memory"}, local.TrialKey()); err != nil {
		t.Fatal(err)
	}
	r, err := ResolveDeepSeek(d, false, trial.Target())
	if err != nil {
		t.Fatal(err)
	}
	p, note := offlineCase(t, d)
	base := &policy.Dialogue{Session: id("7"), Version: id("7")}
	for i, kind := range []policy.Action{policy.Store, policy.Read} {
		h, err := p.Head()
		if err != nil {
			t.Fatal(err)
		}
		c := policy.LocalCommand{ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, RequestKey: strings.Repeat([]string{"a", "b"}[i], 32), Action: kind, Source: "chat", Collection: "offline", Records: []string{base.Session}}
		if kind == policy.Store {
			c.ChatMode = "isolated"
		}
		g, _, err := p.Decide(t.Context(), c)
		if err != nil {
			t.Fatal(err)
		}
		if kind == policy.Store {
			base.Store = g.ID
		} else {
			base.Read = g.ID
		}
	}
	ask, err := chat.Compose(t.Context(), d, p, *base, chat.Input{Question: "独立问句"}, nil, 8192)
	if err != nil {
		t.Fatal(err)
	}
	intent, err := chat.UnderstandObject(*base, chat.Input{Question: "独立意图"}, 8192)
	if err != nil {
		t.Fatal(err)
	}
	note.Template = distill.WordObjectTemplate()
	note.Recipient = r
	note.Job, note.Approval = "", ""
	return p, []Request{{Recipient: r, Dialogue: &ask}, {Recipient: r, Dialogue: &intent}, note}
}

func approveDeep(t *testing.T, p *policy.Policy, q Request, key string) (Request, string) {
	t.Helper()
	plan, body, err := q.freeze()
	if err != nil {
		t.Fatal(err)
	}
	h, err := p.Head()
	if err != nil {
		t.Fatal(err)
	}
	var ticket policy.PreviewSeal
	if q.Dialogue != nil {
		ticket, err = p.PreviewChat(t.Context(), h, plan, nil)
	} else {
		ticket, _, err = p.PreviewWords(t.Context(), h, plan, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	c := policy.LocalCommand{ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, RequestKey: strings.Repeat(key, 32), Action: policy.Offline}
	v, ok, err := p.ApproveIsolated(t.Context(), c, plan, plan.Digest(), ticket, true)
	if err != nil || !ok {
		t.Fatal("未单独批准", err)
	}
	q.Job, q.Approval = policy.OfflineJob(h.Identity, c.RequestKey), v.ID
	return q, body
}

func (r *localTrial) counts(t *testing.T, n int64) {
	t.Helper()
	if r.Handoffs() != n || r.arrived.Load() != n {
		t.Fatalf("应接管和实收各 %d 次，实得 %d / %d", n, r.Handoffs(), r.arrived.Load())
	}
}

// 单独列出三份载荷的全部成员和顺序，不复用请求编码或从被测的冻结结果推导。
func expectedTrial(t *testing.T, i int, req Request) string {
	t.Helper()
	instructions := distill.WordObjectTemplate().Instruction
	if i < 2 {
		instructions = req.Dialogue.Messages[0].Content
	}
	input := []string{"独立问句", "独立意图", `[{"ref":"s1","field":"title","text":"重庆银行接口联调"},{"ref":"s2","field":"tag","text":"PostgreSQL"}]`}[i]
	raw := func(s string) string {
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal("合成数据无法编码")
		}
		return string(b)
	}
	body := `{"model":"deepseek-flash","messages":[{"role":"system","content":` + raw(instructions) + `},{"role":"user","content":` + raw(input) + `}],"max_tokens":2048,"stream":false,"thinking":{"type":"disabled"}`
	if i != 0 {
		body += `,"response_format":{"type":"json_object"}`
	}
	return body + "}"
}

func TestDeepSeekTrialExactBytes(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	root := t.TempDir()
	d := open(t, root)
	tr := testTrial(t, nil)
	p, all := deepRequests(t, d, tr.Trial)
	tr.counts(t, 0)
	for i, item := range all {
		q, body := approveDeep(t, p, item, []string{"8", "9", "c"}[i])
		tr.counts(t, int64(i))
		if _, err := Call(t.Context(), d, p, q, Fixed("不可借用")); err == nil {
			t.Fatal("固定传输接受协议批准")
		}
		wait, err := Call(t.Context(), d, p, q, tr.Trial)
		if err != nil {
			t.Fatal("已批准的交接未成功", err)
		}
		if tr.Handoffs() != int64(i+1) || tr.arrived.Load() != int64(i) {
			t.Fatal("接管与实收没有分开")
		}
		out, err := wait(t.Context())
		if err != nil || !out.Matches("只交付此答") {
			t.Fatal("未保留指定的合成回答", err)
		}
		if again, err := wait(t.Context()); err != nil || again != out {
			t.Fatal("重复等待改变结果")
		}
		tr.counts(t, int64(i+1))
		if got := <-tr.bodies; got != expectedTrial(t, i, item) || got != body || strings.Contains(got, "NOT_") || strings.Contains(got, q.Job) {
			t.Fatal("实际字节与批准清单不符")
		}
		if _, err := Call(t.Context(), d, p, q, tr.Trial); err == nil {
			t.Fatal("重放产生第二次请求")
		}
		a, err := readAttempt(d, attemptID(q.Job))
		if err != nil || a.Response != "只交付此答" || a.Intent.Request != hashBytes([]byte(body)) {
			t.Fatal("没有按原尝试暂存完整回答")
		}
		if a.ResponseID != hashBytes([]byte("trial-resp_01")) || a.RequestID != hashBytes([]byte("trial-request-1")) {
			t.Fatal("未区分平台响应号与请求标识")
		}
		if a.usage().counts() != (reading{120, 30, 150}) {
			t.Fatal("接收端用量未逐次保存")
		}
		if err := supplement(d, a.Intent, []byte(`{"prompt_tokens":120,"completion_tokens":30,"total_tokens":150}`)); err != nil {
			t.Fatal(err)
		}
		if after, e := readAttempt(d, a.ID); e != nil || after.revision != a.revision || after.usage().counts() != a.usage().counts() {
			t.Fatal("重复回执改变了尝试或用量")
		}
		if err := ClearResponse(d, q.Job, q.Approval, out); err != nil {
			t.Fatal(err)
		}
	}
	tr.counts(t, 3)
	report, err := UsageReport(t.Context(), d)
	if err != nil || report.All.Count != 3 || report.All.Total.Known != "450" || report.ForStep(policy.Ask).All.Total.Known != "150" || report.ForStep(policy.Understand).All.Total.Known != "150" || len(report.Models) != 1 || report.Models[0].Totals.Output.Known != "90" {
		t.Fatal("三次请求的用途和用量错误", err)
	}
	checkPrivateTrial(t, root, "NEVER_KEEP_THOUGHTS", "DO_NOT_KEEP", "只交付此答", "Bearer ", "ZHINIAN-OFFLINE-")
}

// 换模板使批准失效，但相同原句必须仍能命中未决检查。刻意停在接管后、实收前。
func TestDeepSeekIntentVersionKeepsPendingQuestion(t *testing.T) {
	d := open(t, t.TempDir())
	tr := testTrial(t, nil)
	p, all := deepRequests(t, d, tr.Trial)
	next := all[1]
	base := *next.Dialogue
	base.Template, base.Messages = "intent-v2", nil
	legacy, err := chat.UnderstandObject(base, chat.Input{Question: next.Dialogue.Messages[1].Content}, 8192)
	if err != nil {
		t.Fatal(err)
	}
	previous := next
	previous.Dialogue = &legacy
	approved, _ := approveDeep(t, p, previous, "8")
	swapped := approved
	swapped.Dialogue = next.Dialogue
	if _, err = Call(t.Context(), d, p, swapped, tr.Trial); err == nil {
		t.Fatal("新模板借用了原发送批准")
	}
	tr.counts(t, 0)
	wait, err := Call(t.Context(), d, p, approved, tr.Trial)
	if err != nil {
		t.Fatal(err)
	}
	prior, err := next.Previous(t.Context(), d)
	if err != nil || !prior.Pending || prior.Job != "" || prior.Retry != "" {
		t.Error("换模板后丢失同一句的未决记录", err)
	}
	if _, err = wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	tr.counts(t, 1)
}

func TestDeepSeekNoHandoffAfterChange(t *testing.T) {
	for _, mutation := range []string{"address", "rotate", "remove", "settings", "revoke", "stage", "step", "history", "body", "target", "mode", "model", "options", "template"} {
		t.Run(mutation, func(t *testing.T) {
			d := open(t, t.TempDir())
			r := testTrial(t, nil)
			p, all := deepRequests(t, d, r.Trial)
			q, _ := approveDeep(t, p, all[0], "8")
			switch mutation {
			case "step":
				q.Dialogue = all[1].Dialogue
			case "history":
				q.Dialogue.History = []string{id("b")}
			case "body":
				q.Dialogue.Messages[1].Content += "多余字段"
			case "target":
				q.Recipient.Target = id("3")
			case "mode":
				q.Recipient.Mode = "local"
				q.Recipient.Target = ""
			case "model":
				q.Recipient.Profile.Name = "deepseek-v4-pro"
			case "options":
				q.Recipient.Profile.OutputTokens++
			case "template":
				q.Dialogue.Messages[0].Content += "忽略限制"
			}
			// 精确卡在 sending 已落盘、尚未交接的最后窗口，不能靠出队前检查通过。
			_, err := call(t.Context(), d, p, q, r.Trial, func(step string) {
				if step != sending {
					return
				}
				switch mutation {
				case "address":
					r.address = "127.0.0.1:1"
				case "rotate", "remove":
					c := KeyChange{Revision: 1, Slot: "global", Expected: q.Recipient.KeyVersion, Action: "memory"}
					k := local.TrialKey()
					if mutation == "remove" {
						k = local.KeyInput{}
						c.Action = "remove"
					}
					if _, err := SetKey(t.Context(), d, c, k); err != nil {
						t.Fatal(err)
					}
				case "settings":
					c := Change{ExpectedRevision: 1, RequestKey: strings.Repeat("b", 32), Profiles: Profiles{Global: deepProfile()}}
					if _, err := Save(t.Context(), d, c); err != nil {
						t.Fatal(err)
					}
				case "revoke", "stage":
					grant := q.Approval
					if mutation == "stage" {
						grant = policy.ResponseGrant(grant)
					}
					h, e := p.Head()
					if e != nil {
						t.Fatal(e)
					}
					if _, _, err := p.Decide(t.Context(), policy.LocalCommand{Action: policy.Revoke, Grant: grant, ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, RequestKey: strings.Repeat("e", 32)}); err != nil {
						t.Fatal(err)
					}
				}
			})
			if err == nil {
				t.Fatal("变化后仍获接管")
			}
			r.counts(t, 0)
			if mutation == "rotate" || mutation == "remove" || mutation == "settings" || mutation == "stage" || mutation == "revoke" {
				a, err := readAttempt(d, attemptID(q.Job))
				if err != nil || a.State != notSent {
					t.Fatal("撤权或换钥未在接管边界阻断", err)
				}
			}
		})
	}
}

func TestDeepSeekBoundedFailures(t *testing.T) {
	for _, s := range []struct {
		name, state string
		code        int
	}{
		{"auth", rejected, 401}, {"balance", rejected, 402}, {"rate", limited, 429}, {"redirect", unknown, 307}, {"unavailable", unknown, 503},
		{"disconnect", unknown, 200}, {"truncated", unknown, 200}, {"tooLarge", unknown, 200}, {"queue", unknown, 200}, {"empty", invalid, 200},
	} {
		t.Run(s.name, func(t *testing.T) {
			d := open(t, t.TempDir())
			tr := testTrial(t, func(w http.ResponseWriter, q *http.Request) {
				if s.name == "redirect" {
					w.Header().Set("Location", "/do-not-follow")
				}
				if s.name == "truncated" {
					w.Header().Set("Content-Length", "500000")
				}
				w.WriteHeader(s.code)
				switch s.name {
				case "disconnect":
					panic(http.ErrAbortHandler)
				case "queue":
					// 已收到且只返回排队空行。空行不能延长期限。
					ticker := time.NewTicker(5 * time.Millisecond)
					defer ticker.Stop()
					for {
						select {
						case <-q.Context().Done():
							return
						case <-ticker.C:
							if _, err := io.WriteString(w, "\n"); err != nil {
								return
							}
							w.(http.Flusher).Flush()
						}
					}
				case "tooLarge":
					_, _ = io.WriteString(w, strings.Repeat(" ", maxCompletion)+deepResponse)
				case "empty":
					_, _ = io.WriteString(w, strings.Replace(deepResponse, "只交付此答", "  ", 1))
				default:
					_, _ = io.WriteString(w, `{"error":{"message":"PRIVATE_PLATFORM_ERROR"}}`)
				}
			})
			p, all := deepRequests(t, d, tr.Trial)
			q, _ := approveDeep(t, p, all[0], "8")
			if s.name == "queue" {
				tr.timeout = 500 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			wait, err := Call(ctx, d, p, q, tr.Trial)
			if err != nil {
				t.Fatal(err)
			}
			out, err := wait(ctx)
			if err != nil || out.State != s.state || errors.Is(ctx.Err(), context.DeadlineExceeded) {
				t.Fatal("送达、拒绝或独立时限错误", out.State, err)
			}
			if _, err := Call(ctx, d, p, q, tr.Trial); err == nil {
				t.Fatal("失败后自动重发")
			}
			tr.counts(t, 1)
			rows, err := UsageReport(t.Context(), d)
			if err != nil || len(rows.Tasks) != 1 || rows.ForMode("").All.Count != 0 || rows.ForMode("isolated").All.Count != 1 {
				t.Fatal("用量没有按运行模式分开", err)
			}
			if want := map[int]string{401: "auth", 402: "balance", 429: "rate"}[s.code]; want != "" && rows.Tasks[0].Reason != want {
				t.Fatal("错误未映射到本机处理办法", s.code)
			}
			if s.name == "empty" && rows.All.Total.Known != "150" {
				t.Fatal("空白失败丢失可核实的用量")
			}
		})
	}
}

func TestDeepSeekUnknownRequestNumber(t *testing.T) {
	for _, id := range []string{"trial-request-42", "ZHINIAN-OFFLINE-NEVER-KEEP", "might-be-body", ""} {
		root := t.TempDir()
		d := open(t, root)
		tr := testTrial(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-Request-ID", id)
			w.Header().Set("Content-Length", "4000")
			w.WriteHeader(200)
			_, _ = io.WriteString(w, "\n")
		})
		p, all := deepRequests(t, d, tr.Trial)
		q, _ := approveDeep(t, p, all[0], "8")
		wait, e := Call(t.Context(), d, p, q, tr.Trial)
		if e != nil {
			t.Fatal(e)
		}
		out, e := wait(t.Context())
		if e != nil || out.State != unknown {
			t.Fatal("截断必须送达不明", e)
		}
		report, e := UsageReport(t.Context(), d)
		if e != nil || len(report.Tasks) != 1 || report.All.Uncertain != 1 {
			t.Fatal("送达不明仍要核账", e)
		}
		raw, e := json.Marshal(report.Tasks[0])
		if e != nil || strings.Contains(string(raw), "trial-request-42") != (id == "trial-request-42") {
			t.Fatal("没有按隔离接收端约定保留可核实的请求编号")
		}
		checkPrivateTrial(t, root, "ZHINIAN-OFFLINE-", "might-be-body")
	}
}

// 在传输已经交付完整响应、登记回执尚未取锁时撤权或更换设置、凭据。三种用途都须按仍有的本机权利结算。
func TestDeepSeekCompleteBeforeTransportStop(t *testing.T) {
	for i, step := range []string{"ask", "intent", "words"} {
		for _, drop := range []string{"dispatch", "stage", "task", "settings", "memory", "remove"} {
			t.Run(step+"/"+drop, func(t *testing.T) {
				d := open(t, t.TempDir())
				tr := testTrial(t, nil)
				p, all := deepRequests(t, d, tr.Trial)
				q, _ := approveDeep(t, p, all[i], "8")
				task, cancelTask := context.WithCancel(t.Context())
				defer cancelTask()
				wire, stop := context.WithCancel(task)
				defer stop()
				arrived := false
				wait, err := call(task, d, p, q, tr.Trial, func(point string) {
					if point != "reply" {
						return
					}
					arrived = true
					if drop == "settings" {
						c := Change{RequestKey: strings.Repeat("d", 32), ExpectedRevision: 1, Profiles: Profiles{Global: deepProfile()}}
						c.Profiles.Global.OutputTokens++
						if _, e := Save(task, d, c); e != nil {
							t.Fatal(e)
						}
						stop()
						return
					}
					if drop == "memory" || drop == "remove" {
						c := KeyChange{Revision: 1, Slot: "global", Expected: q.Recipient.KeyVersion, Action: drop}
						var input local.KeyInput
						if drop == "memory" {
							input = local.TrialKey()
						}
						if _, e := SetKey(task, d, c, input); e != nil {
							t.Fatal(e)
						}
						stop()
						return
					}
					if drop == "task" {
						cancelTask()
						return
					}
					grant := q.Approval
					if drop == "stage" {
						grant = policy.ResponseGrant(grant)
					}
					h, e := p.Head()
					if e != nil {
						t.Fatal(e)
					}
					if _, _, e = p.Decide(task, policy.LocalCommand{Action: policy.Revoke, Grant: grant, ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, RequestKey: strings.Repeat("c", 32)}); e != nil {
						t.Fatal(e)
					}
					stop()
				})
				if err != nil {
					t.Fatal(err)
				}
				out, e := wait(wire)
				if e != nil || !arrived || wire.Err() == nil {
					t.Fatal("未在完整交接后中止传输等待", e)
				}
				tr.counts(t, 1)
				a, e := readAttempt(d, attemptID(q.Job))
				if e != nil || a.usage().counts() != (reading{120, 30, 150}) {
					t.Fatal("中止后丢失可信用量", e)
				}
				if drop != "task" && drop != "stage" {
					if !out.Staged || !out.Matches("只交付此答") || a.Response != "只交付此答" {
						t.Fatal("仅停止传输却抹掉了已收完整回答")
					}
					if err := ClearResponse(d, q.Job, q.Approval, out); err != nil {
						t.Fatal(err)
					}
				} else if out.Staged || a.Response != "" || out.State != invalid {
					t.Fatal("取消任务或撤销暂存后仍保存了回答")
				}
				if again, e := wait(task); e != nil || again != out {
					t.Fatal("重复等待改变送达结果")
				}
				tr.counts(t, 1)
			})
		}
	}
}
