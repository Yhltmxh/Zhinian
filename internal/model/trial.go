package model

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Trial 只为测试程序中启动的 HTTPS 接收端服务，工作台不能构造或替换。
type Trial struct {
	target      string
	address     string
	roots       *x509.CertPool
	certificate string
	handoffs    atomic.Int64
	timeout     time.Duration
}

// NewTrial 只绑定测试创建的本机接收端，关闭监听和等待处理器退出由创建者负责。
// 正常构建即使取得相同地址也不能打开测试传输，不接受自填地址、环境代理或系统证书。
func NewTrial(s *httptest.Server) (*Trial, error) {
	if !testing.Testing() || s == nil || s.Listener == nil || s.TLS == nil || s.Certificate() == nil {
		return nil, ErrInvalid
	}
	addr, ok := s.Listener.Addr().(*net.TCPAddr)
	if !ok || addr.IP.String() != "127.0.0.1" || addr.Port <= 0 || s.URL != "https://"+addr.String() {
		return nil, ErrInvalid
	}
	roots := x509.NewCertPool()
	roots.AddCert(s.Certificate())
	certificate := hashBytes(s.Certificate().Raw)
	target := hashBytes([]byte(s.URL + "\x00" + certificate))
	// 平台可能排队约十分钟。设置包括排队和读取在内的期限，不能靠持续空行续期。
	return &Trial{target: target, certificate: certificate, address: addr.String(), roots: roots, timeout: 12 * time.Minute}, nil
}

// Target 是核对本次接收端身份的摘要，重开后不得借新监听端补发。
func (s *Trial) Target() string {
	if s == nil {
		return ""
	}
	return s.target
}

// Handoffs 只统计同步接管次数。独立接收端须另核实收次数和内容。
func (s *Trial) Handoffs() int64 { return s.handoffs.Load() }

func (s *Trial) destination() (string, bool) {
	if s == nil || !testing.Testing() || s.roots == nil || s.timeout <= 0 || !digestPattern.MatchString(s.target) {
		return "", false
	}
	// 接管前重核地址。不得把启动时核过的摘要与已改变的连接参数配对。
	if s.target != hashBytes([]byte("https://"+s.address+"\x00"+s.certificate)) {
		return "", false
	}
	return s.target, true
}

// 接管在提交锁内，连接和等待在锁外。一次传输使用独立 HTTP/1 连接，不经 Client 跟随跳转，
// 也不允许库按可重放正文、空闲连接或环境代理重新交接。
func (s *Trial) accept(v delivery) func(context.Context) Reply {
	address, roots, timeout := s.address, s.roots, s.timeout
	s.handoffs.Add(1)
	return func(ctx context.Context) Reply {
		work, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		unknownReply := Reply{Finish: "timeout"}
		req, err := http.NewRequestWithContext(work, http.MethodPost, "https://"+address+"/chat/completions", strings.NewReader(v.body))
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
			TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, TLSHandshakeTimeout: 5 * time.Second,
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				// 只按已绑定的 IPv4 字面地址拨号。即使调用参数误换成官方地址也不能解析或外连。
				if addr != address {
					return nil, ErrInvalid
				}
				dial := net.Dialer{Timeout: 5 * time.Second}
				return dial.DialContext(ctx, "tcp4", address)
			},
		}
		defer transport.CloseIdleConnections()
		res, err := transport.RoundTrip(req)
		if err != nil {
			return unknownReply
		}
		// 先核对响应头。即使正文随后中断也能按本机试验编号查账，禁止据此推断送达。
		if ids := res.Header.Values("X-Request-ID"); len(ids) == 1 && serviceID.MatchString(ids[0]) {
			unknownReply.requestID = hashBytes([]byte(ids[0]))
			if trialNumber.MatchString(ids[0]) {
				unknownReply.requestNumber = ids[0]
			}
		}
		raw, readErr := io.ReadAll(io.LimitReader(res.Body, maxCompletion+1))
		closeErr := res.Body.Close()
		// 读满并正常关闭后到达的派发撤销不丢弃响应。连接超时、截断或超限仍按不明处理。
		if readErr != nil || closeErr != nil || len(raw) > maxCompletion || work.Err() == context.DeadlineExceeded {
			return unknownReply
		}
		reply := completionReply(res.StatusCode, res.Header.Get("Content-Type"), raw, v.recipient.Profile.Name)
		reply.requestID, reply.requestNumber = unknownReply.requestID, unknownReply.requestNumber
		return reply
	}
}
