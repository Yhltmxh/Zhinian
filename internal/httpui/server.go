// Package httpui 隔离本机浏览器会话，私有操作只经 app 进入业务层。
package httpui

import (
	"context"
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

// Server 只供绑定到 127.0.0.1 动态端口的单个实例使用。
type Server struct {
	// App 是本实例唯一的业务入口，须在启动请求处理前设置。未配置时不提供任务操作。
	App *app.App
	// Activate 由启动器校验一次性唤醒请求。未设置或校验失败时不得创建会话、显示新码或打开页面。
	Activate   func(proof string) (string, error)
	host       string
	display    func(string) error
	now        func() time.Time
	issuing    sync.Mutex
	mu         sync.Mutex
	code       string
	expires    time.Time
	nextTicket time.Time
	tries      int
	sessions   map[string]time.Time
}

// New 按监听所得的 host:port 建立会话，display 只向启动窗口同步显示短码。
// 同一实例不会重叠调用 display，回调失败时不激活短码。
func New(host string, display func(string) error) *Server {
	return &Server{host: host, display: display, now: time.Now, sessions: make(map[string]time.Time)}
}

// PairingCode 在启动窗口显示替代旧码的短码，两分钟内有效，最多尝试五次。
// 失败时应回到启动器提示，不能宣称用户可以配对。
func (s *Server) PairingCode() error {
	return s.issue(false)
}

var errBusy = errors.New("请稍后再申请配对码")

func (s *Server) issue(browser bool) error {
	// 慢窗口可能跨过重发冷却。上一张码还没有显示完就拒绝后来的申请，
	// 避免窗口最后显示的恰是失效码，也不让窗口 I/O 阻塞已配对页面。
	if !s.issuing.TryLock() {
		return errBusy
	}
	defer s.issuing.Unlock()
	if browser {
		if s.now().Before(s.nextTicket) {
			return errBusy
		}
		s.nextTicket = s.now().Add(5 * time.Second)
	}
	s.mu.Lock()
	s.code = ""
	s.mu.Unlock()
	code := rand.Text()[:8]
	if err := s.display(code); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.code = code
	s.expires = s.now().Add(2 * time.Minute)
	s.tries = 5
	return nil
}

func (s *Server) authenticated(r *http.Request) bool {
	_, ok := s.session(r)
	return ok
}

// session 同时给出这张票据的失效时点，方便在等待授权复核时跟踪到期。
func (s *Server) session(r *http.Request) (time.Time, bool) {
	token := r.Header.Get("X-Zhinian-Session")
	s.mu.Lock()
	defer s.mu.Unlock()
	end, ok := s.sessions[token]
	return end, ok && single(r, "X-Zhinian-Session", token) && s.now().Before(end)
}

// exchange 在同一临界区消费票据并签发会话，避免两个页面同时兑付。
func (s *Server) exchange(code string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tries == 0 || !s.now().Before(s.expires) || s.code == "" {
		return ""
	}
	s.tries--
	if code != s.code {
		return ""
	}
	s.code = ""
	for token, end := range s.sessions {
		if !s.now().Before(end) {
			delete(s.sessions, token)
		}
	}
	token := rand.Text()
	s.sessions[token] = s.now().Add(30 * time.Minute)
	return token
}

// 固定错误码只指示恢复方式。解析器错误可能包含原始字段，禁止直接回显。
func fail(w http.ResponseWriter, status int, code string) {
	reply(w, status, map[string]string{"error": code})
}

func reply(w http.ResponseWriter, status int, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		http.Error(w, "response_error", 500)
		return
	}
	writeReply(w, status, data)
}

// writeReply 只接收已编码且获准移交的响应，写连接时不再占用业务锁。
func writeReply(w http.ResponseWriter, status int, data []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// 对端已断开时不能据此重做业务动作。
	if _, err := w.Write(data); err != nil {
		return
	}
}

func single(r *http.Request, key, value string) bool {
	values := r.Header.Values(key)
	return len(values) == 1 && values[0] == value
}

// 绑定实际监听端口，浏览器的同站判定不能代替同源。拒绝重复头，
// 并在读取正文和消耗票据之前检查，避免跨站页面干扰本机操作。
func (s *Server) allowed(r *http.Request) bool {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || peer != "127.0.0.1" || r.Host != s.host || r.URL.RawQuery != "" || r.URL.RawPath != "" {
		return false
	}
	origin := "http://" + s.host
	if len(r.Header.Values("Origin")) > 0 && !single(r, "Origin", origin) {
		return false
	}
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		return r.Method == "GET"
	}
	if !single(r, "X-Zhinian-Request", "1") {
		return false
	}
	if len(r.Header.Values("Sec-Fetch-Site")) > 0 && !single(r, "Sec-Fetch-Site", "same-origin") {
		return false
	}
	if r.Method == "GET" {
		return true
	}
	if r.Method != "POST" || !single(r, "Origin", origin) {
		return false
	}
	if r.URL.Path == "/api/imports/inspect" {
		return single(r, "Content-Type", "application/octet-stream") && len(r.Header.Values("Content-Encoding")) == 0 && len(r.Header.Values("Content-Disposition")) == 0
	}
	if (strings.HasPrefix(r.URL.Path, "/api/ime/") || strings.HasPrefix(r.URL.Path, "/api/chat/")) && (len(r.Header.Values("Content-Encoding")) != 0 || len(r.Header.Values("Content-Disposition")) != 0) {
		return false
	}
	return single(r, "Content-Type", "application/json")
}

// readBody 也限制分块请求实际字节数，读取未完成时不得进入业务操作。
func readBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		var over *http.MaxBytesError
		if errors.As(err, &over) {
			fail(w, 413, "too_large")
		} else {
			fail(w, 400, "incomplete")
		}
		return nil, false
	}
	return data, true
}

func decode(w http.ResponseWriter, r *http.Request, limit int64, dst any) bool {
	data, ok := readBody(w, r, limit)
	if !ok {
		return false
	}
	if !strings.HasPrefix(strings.TrimSpace(string(data)), "{") || json.Unmarshal(data, dst, json.RejectUnknownMembers(true)) != nil {
		fail(w, 400, "invalid")
		return false
	}
	return true
}

// ServeHTTP 校验本机访问边界后才允许命令进入。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-DNS-Prefetch-Control", "off")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("X-Frame-Options", "DENY")
	// 上传提前拒绝或取消时不为复用连接继续读取剩余正文。
	if r.URL.Path == "/api/imports/inspect" || r.URL.Path == "/api/ime/preview" {
		w.Header().Set("Connection", "close")
	}
	if !s.allowed(r) {
		fail(w, 403, "forbidden")
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		serveAsset(w, r.URL.Path)
		return
	}
	if r.Method == "POST" && r.URL.Path == "/api/activate" {
		proof := r.Header.Get("X-Zhinian-Activation")
		if s.Activate == nil || proof == "" || !single(r, "X-Zhinian-Activation", proof) {
			fail(w, 403, "forbidden")
			return
		}
		if !decode(w, r, 1024, &struct{}{}) {
			return
		}
		receipt, err := s.Activate(proof)
		if err != nil {
			fail(w, 403, "forbidden")
			return
		}
		// 只答复本次启动器。回执、配对短码和页面会话三者不可互换。
		reply(w, 200, map[string]string{"receipt": receipt})
		return
	}
	if r.Method == "POST" && r.URL.Path == "/api/pair" {
		var form struct {
			// Code 是本机窗口显示的一次性票据。
			Code string `json:"code"`
		}
		if !decode(w, r, 1024, &form) {
			return
		}
		token := s.exchange(form.Code)
		if token == "" {
			fail(w, 401, "pair_failed")
			return
		}
		// token 只交付本次页面，30 分钟内有效，不写 Cookie。
		session := map[string]string{"token": token}
		if s.App != nil && s.App.ChatHome() {
			session["home"] = "chat"
		}
		reply(w, 200, session)
		return
	}
	if r.Method == "POST" && r.URL.Path == "/api/ticket" {
		if !decode(w, r, 1024, &struct{}{}) {
			return
		}
		if err := s.issue(true); err != nil {
			if errors.Is(err, errBusy) {
				fail(w, 429, "slow_down")
			} else {
				fail(w, 503, "display_failed")
			}
			return
		}
		// shown 只确认启动窗口完成了显示，不能作为登录凭据。
		reply(w, 200, map[string]bool{"shown": true})
		return
	}
	if !s.authenticated(r) {
		fail(w, 401, "session_expired")
		return
	}
	if r.Method == "POST" && r.URL.Path == "/api/runtime/stop" {
		s.stop(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/chat/") {
		s.chat(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/ime/") {
		s.ime(w, r)
		return
	}
	if r.URL.Path == "/api/settings/models" || r.URL.Path == "/api/settings/credentials" || r.URL.Path == "/api/settings/model-key" {
		s.models(w, r)
		return
	}
	if r.URL.Path == "/api/settings/reminders" {
		s.reminders(w, r)
		return
	}
	if r.URL.Path == "/api/jobs" || strings.HasPrefix(r.URL.Path, "/api/jobs/") {
		s.jobs(w, r)
		return
	}
	if r.URL.Path == "/api/messages" || r.URL.Path == "/api/backups" || r.URL.Path == "/api/backups/review" ||
		r.URL.Path == "/api/imports" || strings.HasPrefix(r.URL.Path, "/api/imports/") ||
		r.URL.Path == "/api/directories" || r.URL.Path == "/api/directories/scan" ||
		r.URL.Path == "/api/archive" || strings.HasPrefix(r.URL.Path, "/api/archive/") ||
		r.URL.Path == "/api/permissions" || strings.HasPrefix(r.URL.Path, "/api/permissions/") {
		s.archive(w, r)
		return
	}
	if r.Method == "POST" && r.URL.Path == "/api/demo" {
		data, ok := readBody(w, r, 1<<20)
		if !ok {
			return
		}
		result, err := app.InspectDemo(data)
		if err != nil {
			fail(w, 400, "invalid_demo")
			return
		}
		reply(w, 200, result)
		return
	}
	fail(w, 404, "missing")
}

// 停止对象由本机配对绑定，命令不能指定其他进程。重复请求仍只停止同一实例。
func (s *Server) stop(w http.ResponseWriter, r *http.Request) {
	var decision struct {
		// Confirm 只有明确传 true 才停止本次配对的实例，省略或传 false 均拒绝。
		Confirm bool `json:"confirm"`
	}
	if !s.command(w, r, &decision) {
		return
	}
	if !decision.Confirm {
		fail(w, 400, "invalid")
		return
	}
	if s.App == nil {
		fail(w, 503, "unavailable")
		return
	}
	end, ok := s.session(r)
	if !ok {
		fail(w, 401, "session_expired")
		return
	}
	ctx, cancel := context.WithDeadline(r.Context(), end)
	defer cancel()
	if err := s.App.RequestStop(ctx); err != nil {
		if !s.authenticated(r) {
			fail(w, 401, "session_expired")
		} else {
			fail(w, 400, "incomplete")
		}
		return
	}
	reply(w, 202, map[string]bool{"stopping": true})
}
