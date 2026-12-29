package httpui

import (
	"encoding/json/v2"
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
	s := New(host, func(value string) { code = value })
	s.PairingCode()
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
	s := New(host, func(value string) { code = value })
	s.now = func() time.Time { return clock }
	s.PairingCode()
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
	s.PairingCode()
	for range 5 {
		if exchange(s, "bad").Code != 401 {
			t.Fatal("应拒绝错码")
		}
	}
	if exchange(s, code).Code != 401 {
		t.Error("五次失败后仍可配对")
	}
	clock = clock.Add(time.Minute)
	s.PairingCode()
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
	s := New(host, func(value string) { code = value })
	s.now = func() time.Time { return now }
	s.PairingCode()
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
	s := New(host, func(value string) { shown = append(shown, value) })
	s.PairingCode()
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
	s := New(host, func(value string) { code = value })
	s.PairingCode()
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
	s := New(host, func(value string) { code = value })
	s.PairingCode()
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
