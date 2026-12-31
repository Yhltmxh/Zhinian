package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

// Simulation 只持有当前进程最近核对的合成凭据。由应用锁串行访问，不能写入配置。
type Simulation struct {
	binding string
	// 递归打印非导出值字段会绕过 String，间接持有以免诊断展开凭据。
	credential *local.DemoCredential
}

// Recipient 只含供用户核对的服务身份和选项。没有传输入口或凭据引用。
type Recipient struct {
	// Revision 绑定当前设置，即使改回旧值也须重看预览。
	Revision uint64 `json:"revision"`
	// Override 为真表示整组选项来自词典专用配置。
	Override bool `json:"override"`
	// Profile 为本批唯一接收方，不重试、不切备用。
	Profile Profile `json:"profile"`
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
	if v.Profiles == nil {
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
