package model

import (
	"encoding/json/v2"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 由旧格式生成同字段的合成服务，只有显式选择自定义时才带新标记。
func customProfile(t *testing.T) Profile {
	t.Helper()
	var p Profile
	if err := json.Unmarshal([]byte(`{"provider":"合成平台","account":"合成甲","endpoint":"https://api.synth.test:8443/v1/chat/completions","protocol":"chat-completions","name":"sample/chat:1","contextTokens":65536,"outputTokens":2048,"custom":true}`), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCustomSettingsAndBinding(t *testing.T) {
	d := open(t, t.TempDir())
	ctx := t.Context()
	p, preset := customProfile(t), deepProfile()
	c := Change{RequestKey: strings.Repeat("1", 32), Profiles: Profiles{Global: p, Dictionary: &preset}}
	if _, err := Save(ctx, d, c); err != nil {
		t.Fatal("不能混合自定义全局和预设词典", err)
	}
	cmd := KeyChange{Revision: 1, Live: true, Slot: "global", Action: "memory"}
	if _, err := SetKey(ctx, d, cmd, local.ServiceTestKey()); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveLive(d, true); err == nil {
		t.Fatal("缺词典凭据时借用了全局")
	}
	cmd.Slot = "dictionary"
	if _, err := SetKey(ctx, d, cmd, local.ServiceTestKey()); err != nil {
		t.Fatal(err)
	}
	for dictionary, want := range map[bool]Profile{false: p, true: preset} {
		r, err := ResolveLive(d, dictionary)
		if err != nil || !r.Valid() || r.Profile != want || r.Override != dictionary {
			t.Fatal("解析到错误接收方", err)
		}
	}
	if _, err := ResolveDeepSeek(d, false, id("a")); err == nil {
		t.Fatal("混入固定试验")
	}
	if _, err := new(Simulation).ResolveChat(d); err == nil {
		t.Fatal("借用演示")
	}
	for _, alt := range []func(*Profile){
		func(v *Profile) { v.Endpoint = "https://other.synth.test/v1/chat/completions" },
		func(v *Profile) { v.Account = "合成乙" },
		func(v *Profile) { v.Provider = "另一平台" },
	} {
		v := p
		alt(&v)
		if p.accountID() == v.accountID() {
			t.Fatal("更换服务商、地址或别名仍共享凭据")
		}
	}
	c.Profiles.Global.Endpoint = "https://other.synth.test/v1/chat/completions"
	c.RequestKey, c.ExpectedRevision = strings.Repeat("2", 32), 1
	if _, err := Save(ctx, d, c); err != nil {
		t.Fatal(err)
	}
	if k, err := LiveKeyStatus(d); err != nil || k.Global.State != "different" || k.Dictionary.State != "memory" {
		t.Fatal("换址导致凭据串用", err)
	}
	if _, err := ResolveLive(d, false); err == nil {
		t.Fatal("换址后仍能取用原凭据")
	}
	if ids, err := d.SnapshotIDs("attempts"); err != nil || len(ids) != 0 {
		t.Fatal("配置触发了派发")
	}
}

func TestCustomRequiresExplicitChoice(t *testing.T) {
	d := open(t, t.TempDir())
	p := customProfile(t)
	for _, bad := range []func(*Profile){
		func(v *Profile) { v.Custom = false },
		func(v *Profile) { v.Provider = "DeepSeek" },
		func(v *Profile) { v.Provider = "sk-synthetic" },
		func(v *Profile) { v.Account = "ZHINIAN-OFFLINE-test" },
		func(v *Profile) { v.Name = "sk-sample" },
		func(v *Profile) { v.Name = "hidden-model-" + strings.Repeat("1", 20) },
		func(v *Profile) { v.Name = "other model" },
		func(v *Profile) { v.Protocol = "other" },
		func(v *Profile) { v.OutputTokens = v.ContextTokens },
		func(v *Profile) { v.Endpoint = "https://example.invalid/chat" },
		func(v *Profile) { v.Endpoint = "https://example.INVALID/chat" },
		func(v *Profile) { v.Endpoint = "https://127.0.0.1:8080/chat" },
		func(v *Profile) { v.Endpoint = "https://localhost/chat" },
		func(v *Profile) { v.Endpoint = "https://api.synth.test" },
		func(v *Profile) { v.Endpoint = "http://api.synth.test/chat" },
		func(v *Profile) { v.Endpoint = "https://api.synth.test/chat?key=sample" },
		func(v *Profile) { v.Endpoint = "https://api.synth.test/sk-fake/chat" },
		func(v *Profile) { v.Endpoint = "https://example@api.synth.test/chat" },
		func(v *Profile) { v.Endpoint = "https://api.synth.test/v1/../chat" },
	} {
		v := p
		bad(&v)
		for _, c := range []Profiles{{Global: v}, {Global: deepProfile(), Dictionary: &v}} {
			if _, err := Save(t.Context(), d, Change{RequestKey: strings.Repeat("3", 32), Profiles: c}); err != ErrInvalid {
				t.Fatal("接受旧、含糊或不安全的配置", err)
			}
		}
	}
	if (Recipient{Profile: p, Revision: 1}).Valid() || (Recipient{Profile: p, Revision: 1, Mode: "isolated", Target: id("a"), KeyVersion: id("b")}).Valid() {
		t.Fatal("自定义服务借用其他模式")
	}
}

func TestCustomServiceApproval(t *testing.T) {
	p := customProfile(t)
	d, policyStore, q := serviceWords(t, p)
	var arrived atomic.Int32
	expected := strings.Replace(strings.Replace(expectedTrial(t, 2, q), "deepseek-flash", p.Name, 1), `,"thinking":{"type":"disabled"}`, "", 1)
	s := officialReceiver(t, func(w http.ResponseWriter, r *http.Request) {
		arrived.Add(1)
		b, err := io.ReadAll(io.LimitReader(r.Body, 256<<10))
		if err != nil || r.TLS == nil || r.TLS.ServerName != "api.synth.test" || r.Host != "api.synth.test:8443" || r.RequestURI != "/v1/chat/completions" || r.Method != http.MethodPost || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ZHINIAN-OFFLINE-3C.") || string(b) != expected {
			t.Error("自定义主机、端口、路径、凭据或正文错误")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, strings.Replace(deepResponse, "deepseek-flash", p.Name, 1))
	})
	ctx := t.Context()
	change := q
	change.Recipient.Profile.Endpoint = "https://other.synth.test/v1/chat/completions"
	if _, err := Call(ctx, d, policyStore, change, s); err == nil || s.Handoffs() != 0 {
		t.Fatal("批准后可替换接收方")
	}
	wait, err := Call(ctx, d, policyStore, q, s)
	if err != nil {
		t.Fatal(err)
	}
	out, err := wait(ctx)
	if err != nil || out.State != received || !out.Staged || arrived.Load() != 1 {
		t.Fatal("未取得一次完整回答", err, out.State)
	}
	usage, err := UsageReport(ctx, d)
	byModel := usage.ForMode("live").Models
	if err != nil || len(byModel) != 1 || !byModel[0].Custom || byModel[0].Model != p.Name || byModel[0].Totals.Count != 1 {
		t.Fatal("用量未按自定义模型归属")
	}
	if _, err := Call(ctx, d, policyStore, q, s); err == nil || s.Handoffs() != 1 {
		t.Fatal("自定义重复派发")
	}
}

// 兼容服务可能返回空工具占位和附加元数据。非空工具、拒答、错误模型和额外输出仍不得交付。
func TestCustomReply(t *testing.T) {
	p := customProfile(t)
	text := strings.Replace(deepResponse, "deepseek-flash", p.Name, 1)
	text = strings.Replace(text, `"created":`, `"service_tier":"default","created":`, 1)
	text = strings.Replace(text, `"role":"assistant"`, `"role":"assistant","annotations":[],"tool_calls":null,"function_call":null,"refusal":null`, 1)
	parse := func(text string) Reply { return p.readReply(200, "application/json", []byte(text)) }
	if v := parse(text); v.Finish != "stop" || v.Content != "只交付此答" {
		t.Fatal("标准文本被空占位或层级标记阻止")
	}
	for _, pair := range [][2]string{
		{p.Name, "unapproved"},
		{`"tool_calls":null`, `"tool_calls":[{}]`},
		{`"annotations":[]`, `"annotations":[1]`},
		{`"function_call":null`, `"function_call":{}`},
		{`"refusal":null`, `"refusal":"停止"`},
		{`"role":"assistant"`, `"role":"assistant","unknown":""`},
		{`"service_tier":"default"`, `"service_tier":{}`},
	} {
		if v := parse(strings.Replace(text, pair[0], pair[1], 1)); v.Finish == "stop" || v.Content != "" {
			t.Fatal("交付了不匹配的响应或工具内容")
		}
	}
	p.Custom = false
	if v := parse(text); v.Finish == "stop" || v.Content != "" {
		t.Fatal("固定协议错误沿用自定义规则")
	}
}

func TestCustomOptions(t *testing.T) {
	q := Request{Recipient: Recipient{Profile: customProfile(t), Mode: "live"}}
	for _, step := range []string{policy.Ask, policy.Understand} {
		body, err := q.completionBody(step, []policy.Message{{Role: "user", Content: "合成"}})
		if err != nil || strings.Contains(body, "thinking") || strings.Contains(body, "tools") || strings.Contains(body, "response_format") != (step == policy.Understand) {
			t.Fatal("错误参数", err)
		}
	}
}
