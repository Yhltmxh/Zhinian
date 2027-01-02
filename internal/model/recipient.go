package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"regexp"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

// Simulation 只持有当前进程最近核对的合成凭据。由应用锁串行访问，不能写入配置。
type Simulation struct {
	binding string
	// 递归打印非导出值字段会绕过 String，间接持有以免诊断展开凭据。
	credential *local.DemoCredential
}

// Recipient 绑定服务、模式与可核对的配置，不含密钥或测试地址。
type Recipient struct {
	// Mode 缺省仍为旧版固定回答。local 仅供配置和预览，isolated 只核对本机传输，live 限预设或已选自定义服务。
	Mode string `json:"mode,omitzero"`
	// KeyVersion 是可失效的随机版本，不能恢复任何密钥片段。
	KeyVersion string `json:"keyVersion,omitzero"`
	// Target 仅在隔离试验绑定启动时生成的回环接收端身份。
	Target string `json:"target,omitzero"`
	// Revision 绑定当前设置，即使改回旧值也须重看预览。
	Revision uint64 `json:"revision"`
	// Override 为真表示整组选项来自词典专用配置。
	Override bool `json:"override"`
	// Profile 为本批唯一接收方，不重试、不切备用。
	Profile Profile `json:"profile"`
}

func stagedMode(mode string) bool { return mode == "isolated" || mode == "live" }

// Stages 表示必须按本次许可暂存并续验服务回答，不能借固定样本恢复。
func (r Recipient) Stages() bool { return stagedMode(r.Mode) }

// Valid 验证已登记的配置与模式组合，不表示当前凭据或审批仍有效。
func (r Recipient) Valid() bool {
	if r.Revision == 0 || !r.Profile.valid() {
		return false
	}
	if r.Mode == "" {
		return !r.Profile.Custom && r.KeyVersion == "" && r.Target == ""
	}
	if !digestPattern.MatchString(r.KeyVersion) {
		return false
	}
	if r.Mode == "isolated" {
		return r.Profile.DeepSeek() && digestPattern.MatchString(r.Target)
	}
	return (r.Mode == "local" || r.Mode == "live") && r.Target == "" && r.Profile.Service()
}

var hiddenModelName = regexp.MustCompile(`^hidden-model-[0-9a-f]{20}$`)

// DisplayName 给旧演示中疑似凭据的模型名生成稳定的展示编号，任务和用量沿用同一编号。
// 对旧版恰好使用该编号格式的普通名称也做转换，以免把两个不同的模型合成一个。
func DisplayName(name string) string {
	const prefix = "hidden-model-"
	if secretAlias(name) || hiddenModelName.MatchString(name) {
		return prefix + hashBytes([]byte("legacy-model-v1\x00" + name))[:20]
	}
	return name
}

// ForHistory 仅生成历史展示副本。旧演示接受过与凭据前缀相同的别名，不能回显到工作台。
// 请求、许可和回执的归属仍按未修改的原值核对。
func (r Recipient) ForHistory() Recipient {
	if r.Mode == "" {
		r.Profile.Name = DisplayName(r.Profile.Name)
		if secretAlias(r.Profile.Provider) {
			r.Profile.Provider = "旧服务商已隐藏"
		}
		if secretAlias(r.Profile.Account) {
			r.Profile.Account = "旧别名已隐藏"
		}
	}
	return r
}

// Fingerprint 固定设置来源、修订和所有模型选项。该摘要本身不代表授权。
func (r Recipient) Fingerprint() string {
	b, err := json.Marshal(r)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Resolve 从当前配置选取词典模型。切换任何选项均生成新的临时合成凭据，不探测端点。
func (s *Simulation) Resolve(data *local.Data) (Recipient, error) {
	return s.resolve(data, true)
}

// ResolveChat 只选全局默认。即使存在词典设置，问答也不能切换接收方。
func (s *Simulation) ResolveChat(data *local.Data) (Recipient, error) { return s.resolve(data, false) }

func (s *Simulation) resolve(data *local.Data, dictionary bool) (Recipient, error) {
	v, err := Load(data)
	if err != nil {
		return Recipient{}, err
	}
	if v.Profiles == nil || v.Profiles.Global.Custom || v.Profiles.Dictionary != nil && v.Profiles.Dictionary.Custom {
		return Recipient{}, ErrInvalid
	}
	profile, err := v.Profiles.ForDictionary()
	if err != nil {
		return Recipient{}, err
	}
	if !dictionary {
		profile = v.Profiles.Global
	}
	r := Recipient{Revision: v.Revision, Override: dictionary && v.Profiles.Dictionary != nil, Profile: profile}
	binding := r.Fingerprint()
	if s.binding != binding {
		credential, err := local.NewDemoCredential(binding)
		if err != nil {
			return Recipient{}, ErrStorage
		}
		s.binding, s.credential = binding, &credential
	}
	if s.credential == nil || !s.credential.Matches(binding) {
		return Recipient{}, ErrStorage
	}
	return r, nil
}
