package local

import (
	"crypto/rand"
	"runtime"
	"strings"
)

// DemoCredential 是本次进程为离线核对合成的临时凭据。不提供密钥输入、取值或落盘接口。
type DemoCredential struct {
	value string
	check string
}

// NewDemoCredential 仅接收服务身份摘要。Windows 沿用当前用户保护，失败则暂停。
// Linux 开发时只在内存中保留合成值，不能将此路径用于接入真实服务。
func NewDemoCredential(binding string) (DemoCredential, error) {
	if !validFingerprint(binding) {
		return DemoCredential{}, errUnsafe
	}
	raw := "ZHINIAN-OFFLINE-" + binding + "-" + rand.Text()
	value := raw
	if runtime.GOOS == "windows" {
		var err error
		value, err = sealContact(raw)
		if err != nil {
			return DemoCredential{}, errUnsafe
		}
	}
	return DemoCredential{value: value, check: digest([]byte(raw))}, nil
}

// Matches 只确认合成值未损坏且对应本次接收方，不授予调用权限。
func (d DemoCredential) Matches(binding string) bool {
	if d.value == "" || !validFingerprint(binding) {
		return false
	}
	raw := d.value
	if runtime.GOOS == "windows" {
		var err error
		raw, err = unsealContact(d.value)
		if err != nil {
			return false
		}
	}
	return digest([]byte(raw)) == d.check && strings.HasPrefix(raw, "ZHINIAN-OFFLINE-"+binding+"-")
}

// String 避免诊断中出现合成值。
func (DemoCredential) String() string { return "[已隐藏]" }

// GoString 在详细格式中也隐藏内部字段。
func (d DemoCredential) GoString() string { return d.String() }
