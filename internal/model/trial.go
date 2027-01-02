package model

import (
	"context"

	"crypto/x509"

	"net"

	"net/http/httptest"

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

func (s *Trial) destination(Profile) (string, bool) {
	if s == nil || !testing.Testing() || s.roots == nil || s.timeout <= 0 || !digestPattern.MatchString(s.target) {
		return "", false
	}
	// 接管前重核地址。不得把启动时核过的摘要与已改变的连接参数配对。
	if s.target != hashBytes([]byte("https://"+s.address+"\x00"+s.certificate)) {
		return "", false
	}
	return s.target, true
}

// 仅移交已经核过监听身份的试用请求，不能从普通程序或正式传输复用此入口。
func (s *Trial) accept(v delivery) func(context.Context) Reply {
	if _, ok := s.destination(v.recipient.Profile); !ok || v.recipient.Mode != "isolated" || !v.recipient.Profile.DeepSeek() {
		return nil
	}
	s.handoffs.Add(1)
	return (httpsRoute{endpoint: "https://" + s.address + "/chat/completions", host: s.address, loopback: s.address, roots: s.roots, timeout: s.timeout}).wait(v)
}
