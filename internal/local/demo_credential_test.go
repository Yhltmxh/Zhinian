package local

import (
	"encoding/json/v2"
	"fmt"
	"runtime"
	"strings"
	"testing"
)

func TestDemoCredentialOnlyMatchesItsBinding(t *testing.T) {
	binding := digest([]byte("synthetic-account"))
	if _, err := NewDemoCredential("bad"); err == nil {
		t.Fatal("未绑定账号")
	}
	a, err := NewDemoCredential(binding)
	if err != nil || !a.Matches(binding) {
		t.Fatal("未能核对合成凭据", err)
	}
	b, err := NewDemoCredential(binding)
	if err != nil || a == b || a.Matches(digest([]byte("other"))) || (DemoCredential{}).Matches(binding) {
		t.Fatal("凭据复用或错误匹配")
	}
	if runtime.GOOS == "windows" && (strings.Contains(a.value, binding) || strings.Contains(a.value, "ZHINIAN-OFFLINE-")) {
		t.Fatal("当前用户保护没有生效")
	}
	raw, err := json.Marshal(a)
	if err == nil || len(raw) != 0 || strings.Contains(fmt.Sprintf("%v %#v %v", a, a, err), a.value) {
		t.Fatal("输出含凭据")
	}
	a.value = "bad"
	if a.Matches(binding) {
		t.Fatal("接受损坏凭据")
	}
}
