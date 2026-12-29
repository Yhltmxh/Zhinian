package httpui

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const host = "127.0.0.1:53107"

// 构造浏览器同源请求，不把票据或原文写进 URL、响应诊断或测试日志。
func request(method, path, body, token string) *http.Request {
	r := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:61234"
	r.Header.Set("Origin", "http://"+host)
	r.Header.Set("X-Zhinian-Request", "1")
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("X-Zhinian-Session", token)
	}
	return r
}

func serve(s *Server, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func exchange(s *Server, code string) *httptest.ResponseRecorder {
	return serve(s, request("POST", "/api/pair", `{"code":"`+code+`"}`, ""))
}

func paired(t *testing.T, s *Server, code string) string {
	t.Helper()
	res := exchange(s, code)
	var reply struct {
		Token string `json:"token"`
	}
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &reply) != nil || len(reply.Token) < 24 || res.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("短码首次应换得不缓存的页面会话，状态 %d", res.Code)
	}
	return reply.Token
}

func TestPairOnce(t *testing.T) {
	var code string
	s := New(host, func(value string) error { code = value; return nil })
	if err := s.PairingCode(); err != nil {
		t.Fatal(err)
	}
	if len(code) != 8 {
		t.Fatal("启动窗口未显示 8 位短码")
	}
	paired(t, s, code)
	if w := exchange(s, code); w.Code != 401 || strings.Contains(w.Body.String(), code) {
		t.Error("票据重放应失败，且不回显")
	}
}

func TestPairBoundaries(t *testing.T) {
	var code string
	clock := time.Unix(1000, 0)
	s := New(host, func(value string) error { code = value; return nil })
	s.now = func() time.Time { return clock }
	if err := s.PairingCode(); err != nil {
		t.Fatal(err)
	}
	for name, alter := range map[string]func(*http.Request){
		"host":             func(r *http.Request) { r.Host = "localhost:53107" },
		"origin":           func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:53108") },
		"missing":          func(r *http.Request) { r.Header.Del("Origin") },
		"duplicate origin": func(r *http.Request) { r.Header.Add("Origin", "null") },
		"no header":        func(r *http.Request) { r.Header.Del("X-Zhinian-Request") },
		"type":             func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") },
		"peer":             func(r *http.Request) { r.RemoteAddr = "192.0.2.3:1234" },
		"query":            func(r *http.Request) { r.URL.RawQuery = "code=bad" },
		"foreign":          func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
	} {
		t.Run(name, func(t *testing.T) {
			r := request("POST", "/api/pair", `{"code":"`+code+`"}`, "")
			alter(r)
			w := serve(s, r)
			if w.Code != 403 || w.Header().Get("Access-Control-Allow-Origin") != "" || strings.Contains(w.Body.String(), code) {
				t.Errorf("拒绝不合规的认证请求，得到 %d", w.Code)
			}
		})
	}
	paired(t, s, code)
	if err := s.PairingCode(); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if exchange(s, "bad").Code != 401 {
			t.Fatal("应拒绝错码")
		}
	}
	if exchange(s, code).Code != 401 {
		t.Error("五次失败后仍可配对")
	}
	clock = clock.Add(time.Minute)
	if err := s.PairingCode(); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(2 * time.Minute)
	if exchange(s, code).Code != 401 {
		t.Error("短码过期后仍可配对")
	}
	bad := strings.Repeat("x", 4096)
	if w := exchange(s, bad); w.Code != 413 || strings.Contains(w.Body.String(), bad) {
		t.Error("超限票据未隔离")
	}
}

func TestPrivatePreflight(t *testing.T) {
	now := time.Unix(1000, 0)
	var code string
	s := New(host, func(value string) error { code = value; return nil })
	s.now = func() time.Time { return now }
	if err := s.PairingCode(); err != nil {
		t.Fatal(err)
	}
	const item = `{"title":"合成","messages":[{"role":"user","text":"<img src='https://invalid.example/x'>"}]}`
	run := func(data, token string) *httptest.ResponseRecorder {
		return serve(s, request("POST", "/api/demo", data, token))
	}
	rejected := func(w *httptest.ResponseRecorder, status int) {
		t.Helper()
		if w.Code != status || strings.Contains(w.Body.String(), "invalid.example") || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("拒绝 %d 未满足，状态 %d", status, w.Code)
		}
	}
	data := "[" + item + "," + item + ",{}]"
	rejected(run(data, ""), 401)
	token := paired(t, s, code)
	rejected(run(data, "wrong"), 401)
	rejected(run(item, token), 400)
	rejected(run(strings.Repeat(" ", 1<<20)+data, token), 413)
	w := run(data, token)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"duplicates":1`) || !strings.Contains(w.Body.String(), `"invalid":1`) || !strings.Contains(w.Body.String(), "invalid.example") || !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatalf("配对后预检失败 %d", w.Code)
	}
	now = now.Add(30 * time.Minute)
	rejected(run(data, token), 401)
}

func TestReissueInTerminal(t *testing.T) {
	var shown []string
	s := New(host, func(value string) error { shown = append(shown, value); return nil })
	if err := s.PairingCode(); err != nil {
		t.Fatal(err)
	}
	paired(t, s, shown[0])
	issue := func() *httptest.ResponseRecorder { return serve(s, request("POST", "/api/ticket", "{}", "")) }
	w := issue()
	if len(shown) != 2 || w.Code != 200 || strings.Contains(w.Body.String(), shown[1]) {
		t.Fatalf("仅启动窗口能看到重连码，状态 %d", w.Code)
	}
	if issue().Code != 429 || len(shown) != 2 {
		t.Fatal("连续请求应限流且不覆盖有效短码")
	}
	paired(t, s, shown[1])
}

func TestConcurrentExchange(t *testing.T) {
	var code string
	s := New(host, func(value string) error { code = value; return nil })
	if err := s.PairingCode(); err != nil {
		t.Fatal(err)
	}
	// 两个页面争用同一票据。等待两份响应后核对成功数，不靠延时猜顺序。
	status := make(chan int, 2)
	for range 2 {
		go func() { status <- exchange(s, code).Code }()
	}
	got := []int{<-status, <-status}
	if !(got[0] == 200 && got[1] == 401 || got[0] == 401 && got[1] == 200) {
		t.Errorf("票据必须只成功一次，得到 %v", got)
	}
}

func TestInvalidSessionCannotReachApp(t *testing.T) {
	var code string
	s := New(host, func(value string) error { code = value; return nil })
	if err := s.PairingCode(); err != nil {
		t.Fatal(err)
	}
	token := paired(t, s, code)
	for _, method := range []string{"POST", "GET"} {
		r := request(method, "/api/demo", "[]", token)
		r.Header.Add("X-Zhinian-Session", token)
		if w := serve(s, r); w.Code != 401 {
			t.Fatalf("不能歧义解读认证头，得到 %d", w.Code)
		}
	}
	for _, payload := range []string{"null", `{"code":"abc","code":"xyz"}`, `{"token":"extra"}`} {
		if w := serve(s, request("POST", "/api/pair", payload, "")); w.Code != 400 {
			t.Errorf("异常配对正文应拒绝，得到 %d", w.Code)
		}
	}
}

func TestDisplayIsPartOfIssuing(t *testing.T) {
	// 第一张票据的显示越过五秒冷却。阻止乱序显示，不让最后可见的码失效。
	entered := make(chan string, 1)
	resume := make(chan struct{})
	finished := make(chan int, 1)
	clock := time.Unix(1000, 0)
	s := New(host, func(value string) error {
		if clock.Unix() == 1000 {
			entered <- value
			<-resume
		}
		return nil
	})
	s.now = func() time.Time { return clock }
	issue := func() int { return serve(s, request("POST", "/api/ticket", "{}", "")).Code }
	go func() { finished <- issue() }()
	code := <-entered
	clock = clock.Add(3 * time.Minute)
	status := issue()
	close(resume)
	if <-finished != 200 || status != 429 {
		t.Fatalf("显示未完成时不能覆盖票据，得到 %d", status)
	}
	paired(t, s, code)

	// 显示失败不得报告已显示，也不留下可兑付的票据。
	broken := New(host, func(value string) error { code = value; return errors.New("synthetic") })
	w := serve(broken, request("POST", "/api/ticket", "{}", ""))
	if w.Code != 503 || strings.Contains(w.Body.String(), "synthetic") || exchange(broken, code).Code != 401 {
		t.Fatal("启动窗口不可写时应拒绝兑付并脱敏")
	}
}

func TestExactLifetimeLimits(t *testing.T) {
	var code string
	now := time.Unix(1000, 0)
	s := New(host, func(value string) error { code = value; return nil })
	s.now = func() time.Time { return now }
	if err := s.PairingCode(); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		if exchange(s, "bad").Code != 401 {
			t.Fatal("应拒绝错误短码")
		}
	}
	now = now.Add(2*time.Minute - time.Nanosecond)
	token := paired(t, s, code)
	now = now.Add(30*time.Minute - time.Nanosecond)
	if !s.authenticated(request("POST", "/api/demo", "", token)) {
		t.Error("会话提前到期")
	}
	issue := func() int { return serve(s, request("POST", "/api/ticket", "{}", "")).Code }
	if issue() != 200 {
		t.Fatal("无法申请新码")
	}
	old := code
	now = now.Add(5*time.Second - time.Nanosecond)
	if issue() != 429 {
		t.Error("申请过快却未限流")
	}
	now = now.Add(time.Nanosecond)
	if issue() != 200 || exchange(s, old).Code != 401 {
		t.Error("冷却结束应能重发，且旧码作废")
	}
	paired(t, s, code)
}

func TestActivationIsNotPairing(t *testing.T) {
	s := New(host, func(string) error { t.Fatal("普通 API 不应自行显示配对码"); return nil })
	var calls int
	s.Activate = func(proof string) (string, error) {
		calls++
		if proof != "once" {
			return "", errors.New("不应透出")
		}
		return "reply", nil
	}
	makeRequest := func() *http.Request {
		r := request("POST", "/api/activate", "{}", "")
		r.Header.Set("X-Zhinian-Activation", "once")
		return r
	}
	for _, change := range []func(*http.Request){
		func(r *http.Request) { r.Header.Del("X-Zhinian-Activation") },
		func(r *http.Request) { r.Header.Add("X-Zhinian-Activation", "twice") },
		func(r *http.Request) { r.Header.Set("Origin", "https://invalid.example") },
		func(r *http.Request) { r.Method = "GET" },
		func(r *http.Request) { r.Header.Del("X-Zhinian-Request") },
	} {
		r := makeRequest()
		change(r)
		if w := serve(s, r); w.Code < 400 || calls != 0 {
			t.Fatal("唤醒入口未校验完整请求")
		}
	}
	r := makeRequest()
	r.Header.Set("X-Zhinian-Activation", "invalid")
	if w := serve(s, r); w.Code != 403 || strings.Contains(w.Body.String(), "不应透出") {
		t.Fatal("错误凭据未安全拒绝")
	}
	if w := serve(s, makeRequest()); w.Code != 200 || w.Body.String() != `{"receipt":"reply"}` || len(s.sessions) != 0 || calls != 2 {
		t.Fatal("原实例没有确认唤醒，或误发了登录会话")
	}
	if w := serve(s, request("POST", "/api/demo", "[]", "reply")); w.Code != 401 {
		t.Fatal("唤醒回执可以越权读取")
	}
}
