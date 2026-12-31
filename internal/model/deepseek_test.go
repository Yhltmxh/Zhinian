package model

import (
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

func deepProfile() Profile {
	return Profile{Provider: "DeepSeek", Account: "离线甲", Endpoint: "https://api.deepseek.com/chat/completions", Protocol: "chat-completions", Name: "deepseek-flash", ContextTokens: 1000000, OutputTokens: 2048}
}

func TestDeepSeekSettingsClosed(t *testing.T) {
	d := open(t, t.TempDir())
	c := command()
	c.Profiles = Profiles{Global: deepProfile()}
	for _, bad := range []func(*Profile){
		func(p *Profile) { p.Endpoint = "https://127.0.0.1:9000/chat/completions" },
		func(p *Profile) { p.Endpoint = "https://elsewhere.test/chat/completions" },
		func(p *Profile) { p.Endpoint = "https://api.deepseek.com/v1/chat/completions" },
		func(p *Profile) { p.Provider = "兼容服务" },
		func(p *Profile) { p.Name = "other" },
		func(p *Profile) { p.Account = "ZHINIAN-OFFLINE-DoNotSave" },
		func(p *Profile) { p.ContextTokens = 1 << 24 },
		func(p *Profile) { p.OutputTokens = 500000 },
	} {
		p := deepProfile()
		bad(&p)
		for _, profiles := range []Profiles{{Global: p}, {Global: deepProfile(), Dictionary: &p}} {
			c.Profiles = profiles
			if _, err := Save(t.Context(), d, c); err != ErrInvalid {
				t.Fatal("接受了非官方接收方、错误模型、凭据或过高上限", err)
			}
		}
	}
	c.Profiles = Profiles{Global: deepProfile(), Dictionary: new(sampleProfile())}
	if _, err := Save(t.Context(), d, c); err != ErrInvalid {
		t.Fatal("词典混入旧模拟配置")
	}
	special := deepProfile()
	special.Name = "deepseek-v4-pro"
	c.Profiles.Dictionary = &special
	if _, err := Save(t.Context(), d, c); err != nil {
		t.Fatal("不允许选择指定的两种模型", err)
	}
	if ids, err := d.SnapshotIDs("attempts"); err != nil || len(ids) != 0 {
		t.Fatal("保存设置导致请求")
	}
}

func TestDeepSeekCredentialReference(t *testing.T) {
	d := open(t, t.TempDir())
	ctx := t.Context()
	alt := deepProfile()
	alt.Name = "deepseek-v4-pro"
	c := Change{RequestKey: strings.Repeat("2", 32), Profiles: Profiles{Global: deepProfile(), Dictionary: &alt}}
	if _, err := Save(ctx, d, c); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveDeepSeek(d, false, ""); err == nil {
		t.Fatal("未配置仍能派发")
	}
	cmd := KeyChange{Revision: 1, Slot: "global", Action: "memory"}
	first, err := SetKey(ctx, d, cmd, local.TrialKey())
	if err != nil || first.State != "memory" {
		t.Fatal("未保存全局合成凭据", err)
	}
	talk, err := ResolveDeepSeek(d, false, "")
	if err != nil || talk.Profile != c.Profiles.Global || talk.KeyVersion != first.Version || talk.Override || talk.Mode != "local" {
		t.Fatal("普通配置选错账号或模式", err)
	}
	if _, err := ResolveDeepSeek(d, true, ""); err == nil {
		t.Fatal("词典凭据缺项时用了全局密钥")
	}
	if _, err := SetKey(ctx, d, cmd, local.TrialKey()); err != ErrConflict {
		t.Fatal("旧设置覆盖凭据", err)
	}
	cmd.Slot = "dictionary"
	second, err := SetKey(ctx, d, cmd, local.TrialKey())
	if err != nil {
		t.Fatal(err)
	}
	words, err := ResolveDeepSeek(d, true, id("c"))
	if err != nil || !words.Override || words.Profile != alt || words.KeyVersion == first.Version || words.KeyVersion != second.Version || words.Mode != "isolated" {
		t.Fatal("没有完整选择词典专用配置", err)
	}
	cmd.Expected = second.Version
	rotated, err := SetKey(ctx, d, cmd, local.TrialKey())
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := ResolveDeepSeek(d, true, id("c"))
	if err != nil || replacement.Fingerprint() == words.Fingerprint() || replacement.KeyVersion != rotated.Version {
		t.Fatal("同名账号换钥没有改变批准依据")
	}
	cmd.Expected, cmd.Action = rotated.Version, "remove"
	if _, err = SetKey(ctx, d, cmd, local.KeyInput{}); err != nil {
		t.Fatal(err)
	}
	if _, err = ResolveDeepSeek(d, true, id("c")); err == nil {
		t.Fatal("移除后仍能借全局密钥")
	}
	c.RequestKey, c.ExpectedRevision, c.Profiles.Dictionary = strings.Repeat("3", 32), 1, nil
	if _, err = Save(ctx, d, c); err != nil {
		t.Fatal(err)
	}
	inherited, err := ResolveDeepSeek(d, true, id("c"))
	if err != nil || inherited.Override || inherited.KeyVersion != first.Version || inherited.Profile != talk.Profile {
		t.Fatal("显式恢复全局后未沿用全局配置", err)
	}
	if _, err = SetKey(ctx, d, cmd, local.KeyInput{}); err != ErrConflict {
		t.Fatal("换配置后仍能移除旧引用")
	}
}
