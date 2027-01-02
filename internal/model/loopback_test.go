package model

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/distill"
	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 传输和监听都只编译进测试程序。接收端与证书一起创建，固定 IPv4 回环，不接受外部地址或凭据。
type localReceiver struct {
	endpoint, credential string
	transport            *http.Transport
	handoffs, arrived    atomic.Int32
	packets              chan string
	late                 func(string) error
}

type responseScript struct {
	status     int
	raw        string
	disconnect bool
	truncated  bool
}

func newReceiver(t *testing.T, scripts ...responseScript) *localReceiver {
	t.Helper()
	r := &localReceiver{credential: "trial-" + rand.Text(), packets: make(chan string, len(scripts)+1)}
	wantCredential := r.credential
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		i := int(r.arrived.Add(1)) - 1
		if i >= len(scripts) || req.TLS == nil || req.Method != "POST" || req.RequestURI != "/v1/chat/completions" || req.Header.Get("Content-Type") != "application/json" || req.Header.Get("Authorization") != "Bearer "+wantCredential || req.Header.Get("Cookie") != "" || req.Header.Get("Referer") != "" {
			t.Error("收到未批准的目标、头部或重复的请求")
			w.WriteHeader(400)
			return
		}
		raw, e := io.ReadAll(io.LimitReader(req.Body, (256<<10)+1))
		if e != nil || len(raw) > 256<<10 {
			t.Error("未完整收到一次请求")
			w.WriteHeader(400)
			return
		}
		r.packets <- string(raw)
		script := scripts[i]
		if script.disconnect {
			panic(http.ErrAbortHandler)
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if script.truncated {
			w.Header().Set("Content-Length", "500000")
		}
		if script.status >= 300 && script.status < 400 {
			w.Header().Set("Location", "/must-not-follow")
		}
		w.WriteHeader(script.status)
		_, _ = io.WriteString(w, script.raw)
	}))
	t.Cleanup(srv.Close)
	if !strings.HasPrefix(srv.URL, "https://127.0.0.1:") {
		t.Fatal("需要独立的本机回环接收端")
	}
	r.endpoint = srv.URL + "/v1/chat/completions"
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	r.transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, DisableKeepAlives: true, DisableCompression: true}
	t.Cleanup(r.transport.CloseIdleConnections)
	return r
}

func (r *localReceiver) destination(Profile) (string, bool) {
	if r == nil {
		return "", false
	}
	return r.endpoint, r.endpoint != ""
}

// 同步接管后才可在锁外连接。使用一次 RoundTrip，不继承系统代理、不跟随重定向、不提供重放正文。
func (r *localReceiver) accept(msg delivery) func(context.Context) Reply {
	who, body, late := msg.recipient, msg.body, msg.late
	r.handoffs.Add(1)
	r.late = late
	endpoint, credential, transport := r.endpoint, r.credential, r.transport
	if who.Profile.Endpoint != endpoint {
		return nil
	}
	return func(ctx context.Context) Reply {
		limited, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(limited, http.MethodPost, endpoint, strings.NewReader(body))
		if err != nil {
			return Reply{Finish: "timeout"}
		}
		req.GetBody = nil
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+credential)
		res, err := transport.RoundTrip(req)
		if err != nil {
			return Reply{Finish: "timeout"}
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(res.Body, maxCompletion+1))
		if err != nil {
			return Reply{Finish: "timeout"}
		}
		return completionReply(res.StatusCode, res.Header.Get("Content-Type"), raw, who.Profile.Name)
	}
}

func (r *localReceiver) counts(t *testing.T, n int32) {
	t.Helper()
	if r.handoffs.Load() != n || r.arrived.Load() != n {
		t.Fatalf("接管 %d 次，实收 %d 次，预期各 %d 次", r.handoffs.Load(), r.arrived.Load(), n)
	}
}

func fakeResponse(t *testing.T, content, usage string) responseScript {
	t.Helper()
	text, e := json.Marshal(content)
	if e != nil {
		t.Fatal("准备合成回执失败")
	}
	raw := strings.Replace(plainResponse, `"收到"`, string(text), 1)
	if usage == "" {
		raw = strings.Split(raw, `,"usage":`)[0] + "}"
	} else {
		raw = strings.Split(raw, `,"usage":`)[0] + `,"usage":` + usage + "}"
	}
	return responseScript{status: 200, raw: raw}
}

const (
	trialQuestion  = "本次活动 A 是步行，B 是骑车。请只回复收到"
	followQuestion = "刚才的 B 是什么？"
	intentQuestion = "刚那条的简码我想换一个，就用 pgdb 吧"
)

// 预览阶段固定用途、证据和本机接收端。随后按同一清单另作一次授权。
func approveTrial(t *testing.T, p *policy.Policy, q Request, key string) (Request, string) {
	t.Helper()
	plan, body, e := q.freeze()
	if e != nil {
		t.Fatal(e)
	}
	h, e := p.Head()
	if e != nil {
		t.Fatal(e)
	}
	var seal policy.PreviewSeal
	if q.Dialogue != nil {
		seal, e = p.PreviewChat(t.Context(), h, plan, nil)
	} else {
		seal, _, e = p.PreviewWords(t.Context(), h, plan, nil)
	}
	if e != nil {
		t.Fatal(e)
	}
	c := policy.LocalCommand{ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, Action: policy.Offline, RequestKey: strings.Repeat(key, 32)}
	grant, _, e := p.ApproveOffline(t.Context(), c, plan, plan.Digest(), seal)
	if e != nil {
		t.Fatal(e)
	}
	q.Approval, q.Job = grant.ID, policy.OfflineJob(h.Identity, c.RequestKey)
	return q, body
}

func trialChat(t *testing.T, d *local.Data, p *policy.Policy, base Request, step, question string, history []string, completed ...string) Request {
	t.Helper()
	x := base.Dialogue
	v := policy.Dialogue{Session: x.Session, Store: x.Store, Read: x.Read, Version: hashBytes([]byte(question + strings.Join(history, "")))}
	input := chat.Input{Question: question, History: history}
	var e error
	if step == policy.Understand {
		v, e = chat.Understand(v, input, 7680)
	} else {
		v, e = chat.Compose(t.Context(), d, p, v, input, completed, 7680)
	}
	if e != nil {
		t.Fatal(e)
	}
	return Request{Dialogue: &v, Recipient: base.Recipient, loopback: true}
}

func threePurposes(t *testing.T, d *local.Data, r *localReceiver) (*policy.Policy, []Request) {
	t.Helper()
	p, words := offlineCase(t, d)
	words.Recipient.Profile.Endpoint = r.endpoint
	words.Template = distill.WordTemplate()
	words.loopback = true
	words.Job, words.Approval = "", ""
	session := chatCase(t, d, p, "7", words.Recipient)
	ask := trialChat(t, d, p, session, policy.Ask, trialQuestion, nil)
	intent := trialChat(t, d, p, session, policy.Understand, intentQuestion, nil)
	return p, []Request{ask, intent, words}
}

// 核实批准、尝试和测试端实收完全一致。重复等待和重复提交都不能产生第二次请求。
func trialDelivery(t *testing.T, d *local.Data, p *policy.Policy, r *localReceiver, q Request, approved string, n int32) attempt {
	t.Helper()
	ctx := t.Context()
	wait, e := Call(ctx, d, p, q, r)
	if e != nil {
		t.Fatal("未获接管", e)
	}
	out, e := wait(ctx)
	if e != nil {
		t.Fatal("未登记回执", e)
	}
	if again, e := wait(ctx); e != nil || again != out {
		t.Fatal("重复等待改变了回执", e)
	}
	if _, e = Call(ctx, d, p, q, r); e == nil {
		t.Fatal("重交产生派发")
	}
	r.counts(t, n)
	var got string
	select {
	case got = <-r.packets:
	default:
		t.Fatal("未收到可核实的请求")
	}
	a, e := readAttempt(d, attemptID(q.Job))
	if e != nil || !a.Intent.Loopback || a.Intent.Request != hashBytes([]byte(got)) || got != approved || a.State != out.State || a.Intent.Result != out.Result {
		t.Fatal("试验的批准、接管、实收、落盘不一致", e)
	}
	for _, excluded := range []string{q.Job, q.Approval, r.credential, "NOT_FILENAME", "NOT_TAG", "NOT_BODY", "SESSION_B_ONLY", "LOCAL_CHANGE_ONLY", "WORD_TABLE_ONLY"} {
		if strings.Contains(got, excluded) {
			t.Fatal("带入未选材料或本机标识")
		}
	}
	return a
}

// 每次重新打开数据根后只按同一尝试号和摘要核账，不依靠测试端再给一份回答。
func TestLoopbackProtocolThreePurposesAndUsage(t *testing.T) {
	ctx, path := t.Context(), t.TempDir()
	const suggestion = `[{"ref":"s1","kind":"word","text":"重庆银行","code":"chong qing yin hang"},{"ref":"s2","kind":"phrase","text":"PostgreSQL","code":"znpg"}]`
	const understanding = `{"action":"code","value":"pgdb"}`
	r := newReceiver(t,
		fakeResponse(t, "收到", `{"prompt_tokens":120,"completion_tokens":30,"cost":9}`),
		fakeResponse(t, "骑车", ""),
		fakeResponse(t, understanding, `{"total_tokens":21}`),
		fakeResponse(t, suggestion, `{"total_tokens":32}`),
	)
	var first, second Request
	var original []attempt
	withModelData(t, path, func(d *local.Data) {
		p := policy.New(d)
		profile := sampleProfile()
		profile.Endpoint = r.endpoint
		base := chatCase(t, d, p, "7", Recipient{Revision: 1, Profile: profile})
		ask := trialChat(t, d, p, base, policy.Ask, trialQuestion, nil)
		var body string
		first, body = approveTrial(t, p, ask, "8")
		if len(first.Dialogue.Messages) != 2 || first.Dialogue.Messages[1] != (policy.Message{Role: "user", Content: trialQuestion}) {
			t.Fatal("第一轮混入历史")
		}
		in := chat.Record{Session: first.Dialogue.Session, Turn: chat.Turn{Job: first.Job, Input: chat.Input{Question: trialQuestion}}}
		if e := in.Save(ctx, d, p, first.Dialogue.Store); e != nil {
			t.Fatal(e)
		}
		a := trialDelivery(t, d, p, r, first, body, 1)
		if a.State != received || a.Response != "收到" {
			t.Fatal("未暂存完整回答")
		}
		original = append(original, a)
	})
	withModelData(t, path, func(d *local.Data) {
		p := policy.New(d)
		a, e := readAttempt(d, attemptID(first.Job))
		if e != nil {
			t.Fatal(e)
		}
		v, e := Recover(d, first.Job, first.Approval, a.Intent.Result)
		if e != nil || !v.Matches(a.Response) {
			t.Fatal("无法按原回执续验", e)
		}
		reply := chat.Record{Session: first.Dialogue.Session, Turn: chat.Turn{Job: first.Job, Input: chat.Input{Question: trialQuestion}, Answer: a.Response}}
		if e := reply.Save(ctx, d, p, first.Dialogue.Store); e != nil {
			t.Fatal(e)
		}
		saved, e := chat.Load(ctx, d, p, first.Dialogue.Read, first.Dialogue.Session, first.Job)
		if e != nil {
			t.Fatal(e)
		}
		other := v
		other.answer = hashBytes([]byte("错误回执"))
		if e := ClearResponse(d, first.Job, first.Approval, other); e == nil {
			t.Fatal("不能用另一结果清除原暂存")
		}
		for range 2 {
			if e := ClearResponse(d, first.Job, first.Approval, v); e != nil || !v.Matches(saved.Answer) {
				t.Fatal(e)
			}
		}
		if a, e := readAttempt(d, attemptID(first.Job)); e != nil || a.Response != "" || a.Answer == "" {
			t.Fatal("正式回答保存后应只保留指纹")
		}
		checkTrialDir(t, filepath.Join(path, "private", "attempts", attemptID(first.Job)), "收到")

		q := trialChat(t, d, p, first, policy.Ask, followQuestion, []string{first.Job}, saved.Job)
		var body string
		second, body = approveTrial(t, p, q, "9")
		m := second.Dialogue.Messages
		if len(m) != 4 || m[1] != (policy.Message{Role: "user", Content: trialQuestion}) || m[2] != (policy.Message{Role: "assistant", Content: "收到"}) || m[3] != (policy.Message{Role: "user", Content: followQuestion}) {
			t.Fatal("追问没有按完整问答的原顺序组装")
		}
		b := trialDelivery(t, d, p, r, second, body, 2)
		if b.State != received || b.Response != "骑车" {
			t.Fatal("未按上文取得完整回答")
		}
		report, e := UsageReport(ctx, d)
		if e != nil || !report.Simulation || report.All.Count != 2 || report.All.Total.Known != "150" || report.All.Total.Missing != 1 {
			t.Fatal("缺失用量当成零或重复计数", e)
		}
		for range 2 {
			if e = r.late(`{"total_tokens":40,"price":"NOT_SAVED"}`); e != nil {
				t.Fatal(e)
			}
		}
		original = append(original, b)
		request := trialChat(t, d, p, first, policy.Understand, intentQuestion, nil)
		intent, body := approveTrial(t, p, request, "c")
		if len(intent.Dialogue.Messages) != 2 || intent.Dialogue.Messages[1] != (policy.Message{Role: "user", Content: intentQuestion}) || strings.Contains(body, trialQuestion) || strings.Contains(body, followQuestion) {
			t.Fatal("意图混入问答历史")
		}
		c := trialDelivery(t, d, p, r, intent, body, 3)
		if hint, e := chat.VerifyIntent(intentQuestion, c.Response); e != nil || hint.Value != "pgdb" || hint.Action != "code" {
			t.Fatal("无法核实意图回执", e)
		}
		original = append(original, c)
	})
	// 重启后在同一账本建立独立的笔记来源和批准，不能继承模型问答的授权。
	withModelData(t, path, func(d *local.Data) {
		p, words := offlineCase(t, d)
		words.Recipient.Profile.Endpoint = r.endpoint
		words.Template = distill.WordTemplate()
		words.loopback = true
		q, body := approveTrial(t, p, words, "d")
		var sent completion
		if json.Unmarshal([]byte(body), &sent) != nil || len(sent.Messages) != 2 || sent.Messages[0] != (policy.Message{Role: "system", Content: distill.WordTemplate().Instruction}) || sent.Messages[1] != (policy.Message{Role: "user", Content: `[{"ref":"s1","field":"title","text":"重庆银行接口联调"},{"ref":"s2","field":"tag","text":"PostgreSQL"}]`}) {
			t.Fatal("笔记建议混入未选字段或会话")
		}
		a := trialDelivery(t, d, p, r, q, body, 4)
		var fields []distill.WordInput
		for i, f := range q.Fields {
			fields = append(fields, distill.WordInput{Field: f.Field, Text: f.Text, Evidence: a.Intent.Evidence[i]})
		}
		data, e := distill.ExtractWords(fields, nil, []byte(a.Response))
		if e != nil || len(data.Items) != 2 {
			t.Fatal("合成候选无法按两个字段核验", e)
		}
		original = append(original, a)
	})
	for range 2 {
		withModelData(t, path, func(d *local.Data) {
			for _, a := range original {
				v, e := Recover(d, a.Intent.Job, a.Intent.Approval, a.Intent.Result)
				if e != nil || !v.Matches(a.Response) {
					t.Fatal("未按原任务续验", e)
				}
			}
			report, e := UsageReport(ctx, d)
			ask := report.ForStep(policy.Ask)
			if e != nil || !report.Simulation || report.All.Count != 4 || ask.All.Count != 2 || ask.All.Total.Known != "190" || ask.All.Total.Missing != 0 || ask.All.Input.Missing != 1 || ask.All.Output.Missing != 1 || report.ForStep(policy.Understand).All.Total.Known != "21" || report.ForStep("dictionary.suggest").All.Total.Known != "32" {
				t.Fatal("用途或迟到回执核账不符", e)
			}
		})
	}
	r.counts(t, 4)
}
