package app

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/v2"
	"strings"
)

// IMETrace 在获准阅读版本和对应来源后提供原建议。人工修订始终保留在词表行内。
type IMETrace struct {
	// Row 按保存的稳定行号对应词条。
	Row string `json:"row"`
	// ID 为本次处理步骤号，不代替选择许可。
	ID string `json:"id"`
	// Item 是原候选序号，从 1 起。
	Item int `json:"item"`
	// Mode 说明本地挑选、模拟回答或正式建议。
	Mode string `json:"mode"`
	// Source 是命中字段的文字。
	Source string `json:"source"`
	// Text 保留最初候选。
	Text string `json:"text"`
	// Code 为最初建议的拼音或短码，本地挑选时为空。
	Code string `json:"code"`
}

// 一次加入草稿时的来源。只包含引用，未携带正文、短码和文件路径。
type imeSuggestion struct {
	// IMEInput 绑定单个本地字段或本批全部建议输入。
	IMEInput
	// ID 不随改码或对照版改变。
	ID string `json:"id"`
	// Item 为原批次序号。
	Item int `json:"item"`
	// Read 绑定产生该行时的结果读权。
	Read string `json:"read"`
	// Store 是当时记录决定所需的许可，已提交版本不再依赖保存权。
	Store string `json:"store"`
	// Against 限定本次加入的编辑起点。
	Against IMERef `json:"against"`
	// Revision 核对加入后该项是否收到其他决定。
	Revision uint64 `json:"revision"`
}

// 原行与副本各有稳定行号，引用同一份候选。历史版只认已落稳的采用版本。
type imeOrigin struct {
	// Row 经后台在预览时分配。
	Row string `json:"row"`
	// Suggestion 编辑和复制时原样继承。
	Suggestion imeSuggestion `json:"suggestion"`
	// Version 为第一次采用的版本，草稿阶段暂取拟保存版本。
	Version uint64 `json:"version"`
}

// 版本清单里只记随本版新发生的采用。即使之后版本失权，也不得再次推荐。
type imeAdoption struct {
	// Batch 和 Item 对应原结果中的唯一建议。
	Batch string `json:"batch"`
	// Item 从 1 起，不随当前版本的行号变化。
	Item int `json:"item"`
	// Revision 与暂缓、拒绝共用本批的决定顺序。
	Revision uint64 `json:"revision"`
}

// 原件、许可、项号及对照版都由后台签入临时凭据。勾选和编辑状态仍只留在页面。
// 签名只防页面替换出处，不能证明许可仍有效。预览和保存要按同一来源重新核对。
func (a *App) draftTicket(s imeSuggestion) string {
	raw, err := json.Marshal(s)
	if err != nil {
		return ""
	}
	tag := hmac.New(sha256.New, []byte(a.imeRowKey))
	// 标准库哈希写入总是完整成功。
	_, _ = tag.Write(raw)
	return hex.EncodeToString(tag.Sum(nil)) + "." + base64.RawURLEncoding.EncodeToString(raw)
}

func (a *App) readTicket(token string) (imeSuggestion, error) {
	var q imeSuggestion
	header, body, ok := strings.Cut(token, ".")
	if !ok || !digestID.MatchString(header) || len(body) > 20<<10 {
		return q, ErrInvalid
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(body)
	if err != nil || json.Unmarshal(raw, &q, json.RejectUnknownMembers(true)) != nil || !hmac.Equal([]byte(a.draftTicket(q)), []byte(token)) {
		return imeSuggestion{}, ErrDenied
	}
	return q, nil
}

// 待补、拒绝、暂缓和已采用项都不能直接加入。恢复后重新核对再取本页凭据。
func (a *App) offerRows(v *IMECandidates) {
	if v.Read == "" || v.Store == "" || !v.Compared {
		return
	}
	for i, item := range v.Items {
		if item.State != "pending" || item.Code == "" {
			continue
		}
		conflict := false
		for _, r := range item.Relations {
			if r.Reason == "duplicate" || r.Reason == "shortcut" || r.Reason == "cross" {
				conflict = true
				break
			}
		}
		if !conflict {
			v.Items[i].Ticket = a.draftTicket(imeSuggestion{IMEInput: v.IMEInput, ID: v.ID, Read: v.Read, Store: v.Store, Item: i + 1, Against: v.Against, Revision: v.Revision})
		}
	}
}
