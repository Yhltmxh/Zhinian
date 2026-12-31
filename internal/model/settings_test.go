package model

import (
	"testing"
)

func sampleProfile() Profile {
	return Profile{Provider: "合成甲", Account: "demo-a", Endpoint: "https://api.example.invalid/v1/chat/completions", Protocol: "chat-completions", Name: "sample-1", ContextTokens: 8192, OutputTokens: 512}
}

func TestResolveDictionary(t *testing.T) {
	primary := sampleProfile()
	alternate := primary
	alternate.Account, alternate.Name = "demo-b", "words-v2"
	c := Profiles{Global: primary}
	if p, err := c.ForDictionary(); err != nil || p != primary {
		t.Fatal("未沿用全局默认", err)
	}
	c.Dictionary = &alternate
	if p, err := c.ForDictionary(); err != nil || p != alternate {
		t.Fatal("未采用词典指定项", err)
	}
}

func TestInvalidProfileNeverFallsBack(t *testing.T) {
	setters := []func(*Profile){
		func(p *Profile) { p.Provider = " " }, func(p *Profile) { p.Account = "" }, func(p *Profile) { p.Name = "model\nheader" },
		func(p *Profile) { p.Protocol = "another" }, func(p *Profile) { p.ContextTokens = 0 },
		func(p *Profile) { p.OutputTokens = 0 }, func(p *Profile) { p.OutputTokens = p.ContextTokens },
		func(p *Profile) { p.ContextTokens = 1 << 26 },
	}
	for _, bad := range []string{"http://one.invalid/v1", "https://user:pass@api.invalid/v1", "https://one.invalid/v1?key=marker", "https://one.invalid/v1?", "https://one.invalid/v1#", "https://one.invalid/a/../b", "https://one.invalid:0/v1", "https://one.invalid:65536/v1", "https://one.invalid/a%2fb", "https:///v1", "https://bad..invalid", "file:///tmp/test", "https://one.invalid\\bad", "https://-bad.invalid/v1", "https://[api.example.invalid]/v1", "https://[127.0.0.1]/v1"} {
		setters = append(setters, func(p *Profile) { p.Endpoint = bad })
	}
	for i, change := range setters {
		v := sampleProfile()
		change(&v)
		for _, c := range []Profiles{{Global: v}, {Global: sampleProfile(), Dictionary: &v}} {
			if p, err := c.ForDictionary(); err != ErrInvalid || p != (Profile{}) {
				t.Errorf("错误设置 %d 被接受或切换为另一项", i)
				break
			}
		}
	}
}
