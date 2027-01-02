package model

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Official 只按当次批准的 HTTPS 地址派发。只有普通 Windows 进程可使用系统信任链和网络。
// 测试二进制必须绑定独立回环端和临时证书，零值不可发送。
type Official struct {
	windows bool
	trial   *Trial
}

// WindowsService 仅装配普通 Windows 实例的 HTTPS 出口，不做任何连接或探测。
// 测试进程与其他系统返回 nil，不能回退到其他接收方。
func WindowsService() *Official {
	if runtime.GOOS != "windows" || testing.Testing() {
		return nil
	}
	return &Official{windows: true}
}

// Handoffs 只在本机试验中查询同步接管次数，正式用量须按尝试核对。
func (s *Official) Handoffs() int64 {
	if s == nil || s.trial == nil {
		return 0
	}
	return s.trial.Handoffs()
}

func (s *Official) destination(p Profile) (string, bool) {
	if s == nil || !p.Service() {
		return "", false
	}
	if s.windows && runtime.GOOS == "windows" && !testing.Testing() && s.trial == nil {
		return p.Endpoint, true
	}
	if !s.windows && testing.Testing() {
		if _, ok := s.trial.destination(p); ok {
			return p.Endpoint, true
		}
	}
	return "", false
}

// 接管前已在提交锁内核对获准的完整端点和本次批准。测试只替换实际拨号地址和证书池，
// 请求 URL、Host、TLS 主机校验仍与普通程序一致。没有试验监听时测试进程拒绝连接。
func (s *Official) accept(v delivery) func(context.Context) Reply {
	target, ok := s.destination(v.recipient.Profile)
	if !ok || v.recipient.Mode != "live" || v.recipient.Target != "" {
		return nil
	}
	u, err := url.Parse(target)
	if err != nil {
		return nil
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	route := httpsRoute{endpoint: target, host: net.JoinHostPort(u.Hostname(), port), timeout: 12 * time.Minute}
	if t := s.trial; t != nil {
		route.loopback, route.roots, route.timeout = t.address, t.roots, t.timeout
		t.handoffs.Add(1)
	}
	return route.wait(v)
}

// 每份路由只随一次已经接管的传输进入锁外等待，只从提交锁内核实的接收方构造。
type httpsRoute struct {
	endpoint, host string
	loopback       string
	roots          *x509.CertPool
	timeout        time.Duration
}

// 每次单独建立 HTTP/1 连接。禁用代理、空闲复用和正文重放，不借 Client 处理跳转。
func (r httpsRoute) wait(v delivery) func(context.Context) Reply {
	return func(ctx context.Context) Reply {
		work, cancel := context.WithTimeout(ctx, r.timeout)
		defer cancel()
		unknownReply := Reply{Finish: "timeout"}
		req, err := http.NewRequestWithContext(work, http.MethodPost, r.endpoint, strings.NewReader(v.body))
		if err != nil {
			return unknownReply
		}
		req.GetBody = nil
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+v.credential)
		protocols := new(http.Protocols)
		protocols.SetHTTP1(true)
		transport := &http.Transport{
			Protocols: protocols, DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 32 << 10,
			TLSClientConfig: &tls.Config{RootCAs: r.roots, MinVersion: tls.VersionTLS12}, TLSHandshakeTimeout: 5 * time.Second,
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				if addr != r.host {
					return nil, ErrInvalid
				}
				dial := net.Dialer{Timeout: 5 * time.Second}
				if r.loopback != "" {
					// 即使测试传输参数错误，也只接受指定的 IPv4 回环字面地址，不解析平台域名。
					host, _, err := net.SplitHostPort(r.loopback)
					if !testing.Testing() || err != nil || host != "127.0.0.1" || r.roots == nil {
						return nil, ErrInvalid
					}
					return dial.DialContext(ctx, "tcp4", r.loopback)
				}
				if testing.Testing() || runtime.GOOS != "windows" || v.recipient.Mode != "live" || r.endpoint != v.recipient.Profile.Endpoint || !v.recipient.Profile.Service() || r.roots != nil {
					return nil, ErrInvalid
				}
				return dial.DialContext(ctx, "tcp", addr)
			},
		}
		defer transport.CloseIdleConnections()
		res, err := transport.RoundTrip(req)
		if err != nil {
			return unknownReply
		}
		// 先核对响应头。正文随后中断也只关联原尝试，禁止据此推断送达。
		if ids := res.Header.Values("X-Request-ID"); len(ids) == 1 && serviceID.MatchString(ids[0]) {
			unknownReply.requestID = hashBytes([]byte(ids[0]))
			if v.recipient.Mode == "isolated" && trialNumber.MatchString(ids[0]) {
				unknownReply.requestNumber = ids[0]
			}
		}
		// 101 会把连接所有权交给调用方，继续读不再受请求上下文约束。这里只接受单次 HTTP 回执。
		if res.StatusCode == http.StatusSwitchingProtocols {
			_ = res.Body.Close()
			return unknownReply
		}
		if v.stream && res.StatusCode == http.StatusOK {
			reply := v.recipient.Profile.readStream(res.Header.Get("Content-Type"), res.Body, v.progress)
			if err := res.Body.Close(); err != nil || work.Err() == context.DeadlineExceeded {
				reply.Content, reply.Finish = "", "timeout"
			}
			reply.requestID = unknownReply.requestID
			return reply
		}
		raw, readErr := io.ReadAll(io.LimitReader(res.Body, maxCompletion+1))
		closeErr := res.Body.Close()
		// 读满并正常关闭后到达的派发撤销不丢弃响应。连接超时、截断或超限仍按不明处理。
		if readErr != nil || closeErr != nil || len(raw) > maxCompletion || work.Err() == context.DeadlineExceeded {
			return unknownReply
		}
		reply := v.recipient.Profile.readCompletion(res.StatusCode, res.Header.Get("Content-Type"), raw, v.tools)
		reply.requestID, reply.requestNumber = unknownReply.requestID, unknownReply.requestNumber
		return reply
	}
}
