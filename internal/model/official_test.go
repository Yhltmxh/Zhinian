package model

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/distill"
	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 全部请求都在新的临时根中签收。测试进程不读取用户设置，只用独立前缀的合成值。
func officialWords(t *testing.T) (*local.Data, *policy.Policy, Request) {
	t.Helper()
	return serviceWords(t, deepProfile())
}

func serviceWords(t *testing.T, profile Profile) (*local.Data, *policy.Policy, Request) {
	t.Helper()
	d := open(t, t.TempDir())
	ctx := t.Context()
	c := Change{RequestKey: strings.Repeat("1", 32), Profiles: Profiles{Global: profile}}
	if _, err := Save(ctx, d, c); err != nil {
		t.Fatal(err)
	}
	if _, err := SetKey(ctx, d, KeyChange{Live: true, Revision: 1, Slot: "global", Action: "memory"}, local.ServiceTestKey()); err != nil {
		t.Fatal(err)
	}
	p, q := offlineCase(t, d)
	r, err := ResolveLive(d, true)
	if err != nil {
		t.Fatal(err)
	}
	q.Recipient, q.Template = r, distill.WordObjectTemplate()
	plan, err := q.Plan()
	if err != nil {
		t.Fatal(err)
	}
	h, err := p.Head()
	if err != nil {
		t.Fatal(err)
	}
	ticket, _, err := p.PreviewWords(ctx, h, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	decision := policy.LocalCommand{ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, RequestKey: strings.Repeat("e", 32), Action: policy.Outbound}
	g, fresh, err := p.ApproveLive(ctx, decision, plan, plan.Digest(), ticket, true, true)
	if err != nil || !fresh {
		t.Fatal("独立的正式批准失败", err)
	}
	q.Job, q.Approval = policy.OfflineJob(h.Identity, decision.RequestKey), g.ID
	return d, p, q
}

func officialReceiver(t *testing.T, h http.HandlerFunc) *Official {
	t.Helper()
	service, closeServer, err := NewServiceTrial(h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeServer)
	return service
}

func TestOfficialBoundTransfer(t *testing.T) {
	if WindowsService() != nil {
		t.Fatal("测试进程具有外连能力")
	}
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	d, p, q := officialWords(t)
	var arrived atomic.Int32
	expected := expectedTrial(t, 2, q)
	s := officialReceiver(t, func(w http.ResponseWriter, r *http.Request) {
		arrived.Add(1)
		b, err := io.ReadAll(io.LimitReader(r.Body, 256<<10))
		if err != nil || r.TLS == nil || r.TLS.ServerName != "api.deepseek.com" || r.Host != "api.deepseek.com" || r.RequestURI != "/chat/completions" || r.Method != http.MethodPost || r.ProtoMajor != 1 || r.Header.Get("Content-Type") != "application/json" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ZHINIAN-OFFLINE-3C.") || r.Header.Get("Cookie") != "" || string(b) != expected {
			t.Error("实际接收身份、认证或批准字节不符")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-ID", "trial-request-23")
		_, _ = io.WriteString(w, deepResponse)
	})
	ctx := t.Context()
	for _, wrong := range []Transport{&Official{}, s.trial, Fixed("wrong")} {
		if _, err := Call(ctx, d, p, q, wrong); err == nil {
			t.Fatal("错误传输获得派发")
		}
	}
	if s.Handoffs() != 0 || arrived.Load() != 0 {
		t.Fatal("错误传输已接管")
	}
	wait, err := Call(ctx, d, p, q, s)
	if err != nil {
		t.Fatal("正式清单没有交给本机验证的传输", err)
	}
	for range 2 {
		out, err := wait(ctx)
		if err != nil || out.State != received || !out.Staged {
			t.Fatal("未按原尝试暂存回执", err, out.State)
		}
	}
	if _, e := Call(ctx, d, p, q, s); e == nil || s.Handoffs() != 1 || arrived.Load() != 1 {
		t.Fatal("重复调用或等待导致再次传输")
	}
	row, e := readAttempt(d, attemptID(q.Job))
	if e != nil || row.Simulation || row.Intent.Loopback || row.RequestNumber != "" || row.ResponseID == "" || row.RequestID == "" {
		t.Fatal("未分别记录正式服务的两项标识摘要")
	}
	if v, _, e := ReadResponse(ctx, d, p, q); e != nil || v != "只交付此答" {
		t.Fatal("无法从获准的原回执交接")
	}
	report, err := UsageReport(ctx, d)
	v := report.ForMode("live")
	if err != nil || v.Simulation || len(v.Tasks) != 1 || v.Tasks[0].ResponseDigest != row.ResponseID || v.Tasks[0].RequestDigest != row.RequestID || v.All.Count != 1 || report.ForMode("isolated").All.Count != 0 {
		t.Fatal("与本机试验用量混用", err)
	}
}

func TestOfficialNoRedirectOrUntrustedCertificate(t *testing.T) {
	for _, profile := range []Profile{deepProfile(), customProfile(t)} {
		for _, kind := range []string{"redirect", "identity"} {
			t.Run(profile.Provider+"/"+kind, func(t *testing.T) {
				d, p, q := serviceWords(t, profile)
				var arrived atomic.Int32
				trap := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("跟随重定向") }))
				defer trap.Close()
				s := officialReceiver(t, func(w http.ResponseWriter, r *http.Request) {
					arrived.Add(1)
					http.Redirect(w, r, trap.URL, http.StatusTemporaryRedirect)
				})
				want := int32(1)
				if kind == "identity" {
					// 另一独立监听使用同一 DNS 名称，仍不得信任它的临时证书。
					s.trial.roots = officialReceiver(t, func(http.ResponseWriter, *http.Request) { t.Error("走错接收端") }).trial.roots
					want = 0
				}
				wait, e := Call(t.Context(), d, p, q, s)
				if e != nil {
					t.Fatal(e)
				}
				out, e := wait(context.Background())
				if e != nil || out.State != unknown || arrived.Load() != want || s.Handoffs() != 1 {
					t.Fatal("证书不符或跳转后错误结算", e, out.State)
				}
				if _, e := Call(t.Context(), d, p, q, s); e == nil || arrived.Load() != want || s.Handoffs() != 1 {
					t.Fatal("送达不明被重发")
				}
			})
		}
	}
}

// 卡在发送意图落稳后、同步接管前，避免只测预览时的许可与凭据引用。
func TestOfficialRecheckBeforeTransfer(t *testing.T) {
	for _, change := range []string{"key", "revoke", "response", "settings"} {
		t.Run(change, func(t *testing.T) {
			d, p, q := officialWords(t)
			s := officialReceiver(t, func(http.ResponseWriter, *http.Request) { t.Error("失效批准被交给接收端") })
			ctx := t.Context()
			wait, err := call(ctx, d, p, q, s, func(point string) {
				if point != sending {
					return
				}
				switch change {
				case "key":
					_, e := SetKey(ctx, d, KeyChange{Live: true, Revision: 1, Slot: "global", Action: "memory", Expected: q.Recipient.KeyVersion}, local.ServiceTestKey())
					if e != nil {
						t.Fatal(e)
					}
				case "settings":
					v := deepProfile()
					v.OutputTokens++
					_, e := Save(ctx, d, Change{RequestKey: strings.Repeat("4", 32), ExpectedRevision: 1, Profiles: Profiles{Global: v}})
					if e != nil {
						t.Fatal(e)
					}
				case "revoke", "response":
					grant := q.Approval
					if change == "response" {
						grant = policy.ResponseGrant(grant)
					}
					h, e := p.Head()
					if e != nil {
						t.Fatal(e)
					}
					_, _, e = p.Decide(ctx, policy.LocalCommand{ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, RequestKey: strings.Repeat("7", 32), Grant: grant, Action: policy.Revoke})
					if e != nil {
						t.Fatal(e)
					}
				}
			})
			if wait != nil || err == nil || s.Handoffs() != 0 {
				t.Fatal("撤权或设置改变后仍然接管")
			}
			got, e := readAttempt(d, attemptID(q.Job))
			if e != nil || got.State != notSent || got.Simulation {
				t.Fatal("未按原尝试保留明确未发证据", e)
			}
		})
	}
}

// HTTP 101 会把连接交还调用端。对方不再写入时，仍须在本次限时内关闭并保留请求标识。
func TestOfficialNoUpgrade(t *testing.T) {
	d, p, q := officialWords(t)
	release := make(chan struct{})
	s := officialReceiver(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "Upgrade")
		w.Header().Set("Upgrade", "sample")
		w.Header().Set("X-Request-ID", "request-101")
		w.WriteHeader(http.StatusSwitchingProtocols)
		w.(http.Flusher).Flush()
		<-release
	})
	s.trial.timeout = time.Second
	wait, err := Call(t.Context(), d, p, q, s)
	if err != nil {
		close(release)
		t.Fatal(err)
	}
	done := make(chan struct{})
	defer func() { close(release); <-done }()
	go func() {
		defer close(done)
		out, e := wait(t.Context())
		if e != nil || out.State != unknown || out.Staged {
			t.Error("协议切换后错误判定送达", e)
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("协议切换超过总时限")
	}
	a, e := readAttempt(d, attemptID(q.Job))
	if e != nil || a.RequestID != hashBytes([]byte("request-101")) || a.Response != "" {
		t.Fatal("协议切换后未保留最小回执", e)
	}
	if _, e = Call(t.Context(), d, p, q, s); e == nil || s.Handoffs() != 1 {
		t.Fatal("送达不明时重发")
	}
}
