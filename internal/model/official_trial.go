package model

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// NewServiceTrial 只供测试进程在回环验证正式协议。为本次独立监听生成临时证书，
// 保留与正式请求相同的 HTTPS 主机校验。调用者负责执行返回的关闭函数。
func NewServiceTrial(handler http.Handler) (*Official, func(), error) {
	if !testing.Testing() || handler == nil {
		return nil, nil, ErrInvalid
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, ErrInvalid
	}
	now := time.Now()
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), DNSNames: []string{"api.deepseek.com", "api.synth.test"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature}
	raw, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, priv)
	if err != nil {
		return nil, nil, ErrInvalid
	}
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{raw}, PrivateKey: priv}}, MinVersion: tls.VersionTLS12}
	server.StartTLS()
	trial, err := NewTrial(server)
	if err != nil {
		server.Close()
		return nil, nil, err
	}
	return &Official{trial: trial}, server.Close, nil
}
