// Package model 管理模型选项、请求预览、单次传输、尝试和 Token 用量。正式派发只经 Call 交给 Windows 核对过的接收方。
package model

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// ErrInvalid 表示设置或参数不完整、不支持。错误不包含用户填写的值。
var ErrInvalid = errors.New("模型参数不完整或格式不受支持")

// Profile 指明一项非流式 API 的接收方与技术参数，不接受密钥或计费字段。
type Profile struct {
	// Provider 是用户核对服务商时看到的名称。
	Provider string `json:"provider"`
	// Account 仅为账号别名，不能填写访问凭据。
	Account string `json:"account"`
	// Endpoint 是完整 HTTPS 地址，不含认证信息、查询或片段。
	Endpoint string `json:"endpoint"`
	// Protocol 当前只支持 chat-completions 的非流式文本格式。
	Protocol string `json:"protocol"`
	// Name 是接收方使用的模型标识。
	Name string `json:"name"`
	// ContextTokens 为一次请求上下文总容量，须大于输出上限。
	ContextTokens int `json:"contextTokens"`
	// OutputTokens 是一次回答的最大 Token 数，不是已用量。
	OutputTokens int `json:"outputTokens"`
	// Custom 必须在选用自定义服务时明示。旧设置和预设不编码此字段，保留既有快照和回执指纹。
	Custom bool `json:"custom,omitzero"`
}

// Profiles 提供全局设置和可选的词典专用设置，配置不包含授权。
type Profiles struct {
	// Global 为必须明确设置的默认接收方。
	Global Profile `json:"global"`
	// Dictionary 非空时完整替换全局选项，不能逐项混用两个账号。
	Dictionary *Profile `json:"dictionary"`
}

// ForDictionary 取得本次预览使用的独立值，设置不完整时不得自动切换接收方。
func (c Profiles) ForDictionary() (Profile, error) {
	if !c.Global.valid() || c.Dictionary != nil && !c.Dictionary.valid() {
		return Profile{}, ErrInvalid
	}
	if c.Dictionary != nil {
		return *c.Dictionary, nil
	}
	return c.Global, nil
}

var (
	alias     = regexp.MustCompile(`^[\pL\pN][\pL\pN _.-]{0,63}$`)
	modelName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_./:-]{0,127}$`)
	hostPart  = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
	apiPath   = regexp.MustCompile(`^(/[A-Za-z0-9_.~-]+)*/?$`)
)

func (p Profile) valid() bool {
	return alias.MatchString(p.Provider) && alias.MatchString(p.Account) &&
		strings.TrimSpace(p.Provider) == p.Provider && strings.TrimSpace(p.Account) == p.Account &&
		p.Protocol == "chat-completions" && modelName.MatchString(p.Name) &&
		p.OutputTokens > 0 && p.OutputTokens < p.ContextTokens && p.ContextTokens <= 1<<24 && endpoint(p.Endpoint)
}

// 预览与实际保存都只接受能直接展示且无需解码、拼接或重定向的普通 HTTPS 地址。
// 不做 DNS 查询，也不把通过语法检查当成对服务身份或能力的验证。
func endpoint(raw string) bool {
	if len(raw) > 512 || !strings.HasPrefix(raw, "https://") || strings.ContainsAny(raw, "?#%") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Host == "" || len(u.Hostname()) > 253 || strings.HasSuffix(u.Host, ":") || !apiPath.MatchString(u.Path) {
		return false
	}
	for part := range strings.SplitSeq(u.Hostname(), ".") {
		if !hostPart.MatchString(part) {
			return false
		}
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return false
		}
	}
	for segment := range strings.SplitSeq(u.Path, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}
