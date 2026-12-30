package local

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ErrBackupExcluded 仅表示本项格式或内容不宜复制。实际读取失败或外改不能降为跳过。
var ErrBackupExcluded = errors.New("备份已排除无法确认格式或有凭据标记的内容")

// BackupList 仅含获选类别的文件。各项计数互斥，忽略的目录按入口计一次。
type BackupList struct {
	// Files 沿用核实过的相对路径和身份，复扫时可与首次清单逐项比较。
	Files []BackupEntry
	// Skipped 是未进入的目录、隐藏项或不可安全定位的文件。
	Skipped int
	// Excluded 是不受支持的文件类型、敏感名称或保留区域。
	Excluded int
	// Oversize 是超出本次单文件上限的项数。
	Oversize int
	// Unselected 是用户未选择复制的支持附件数。
	Unselected int
}

// BackupEntry 只能来自一次受限枚举，不接受用户指定的任意路径。
type BackupEntry struct{ file LibraryFile }

// Path 返回本库内的正斜杠相对位置，不能当作重新打开文件的凭据。
func (f BackupEntry) Path() string { return f.file.Path() }

// Read 只在本项复制获准后调用，外改或身份异常时拒绝整项。不会返回任何部分内容。
func (f BackupEntry) Read(ctx context.Context) ([]byte, Baseline, error) {
	if f.file.owner == nil {
		return nil, Baseline{}, errUnsafe
	}
	data, base, err := f.file.owner.ReadFile(ctx, f.file)
	if err != nil {
		return nil, Baseline{}, err
	}
	ext := strings.ToLower(path.Ext(f.file.path))
	if (ext == ".md" || ext == ".txt") && (!utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0) || BackupExcluded(data) {
		return nil, Baseline{}, ErrBackupExcluded
	}
	return data, base, nil
}

var backupStem = strings.NewReplacer("_", "", "-", "")

// 依已枚举的相对位置筛选，不复制保留区、凭据和其他压缩包。
func backupKind(name string) string {
	if !DiscoverablePath(name) || BackupExcluded([]byte(name)) {
		return ""
	}
	for part := range strings.SplitSeq(strings.ToLower(name), "/") {
		stem, _, _ := strings.Cut(part, ".")
		switch backupStem.Replace(stem) {
		case "private", "secrets", "secret", "credentials", "credential", "tokens", "token", "keys", "key", "cache", "logs", "run", "password", "passwords", "idrsa", "ided25519", "apikey", "accesstoken", "refreshtoken", "clientsecret", "authorization", "密钥", "凭据", "凭证", "令牌", "密码":
			return ""
		}
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".md":
		return "markdown"
	case ".txt", ".pdf", ".png", ".jpg", ".jpeg", ".gif", ".bmp", ".webp", ".avif", ".mp3", ".m4a", ".wav", ".mp4", ".webm":
		return "attachment"
	}
	return ""
}

// ForBackup 依本次附件选择筛选清单。调用方仍须在读取前核实备份用途和对应库读权。
func (s Inventory) ForBackup(attachments bool) BackupList {
	list := BackupList{Skipped: s.Skipped}
	for _, file := range s.Files {
		kind := backupKind(file.path)
		switch {
		case kind == "":
			list.Excluded++
		case kind == "attachment" && !attachments:
			list.Unselected++
		case file.size > SnapshotLimit:
			list.Oversize++
		default:
			list.Files = append(list.Files, BackupEntry{file: file})
		}
	}
	return list
}

var credentialField = regexp.MustCompile(`(?i)(?:api[_-]?key|token|client[_-]?secret|password|authorization|credentials?|密码|密钥|凭证|凭据|令牌)["']?[ \t\r\n]*[:=：]`)

// BackupExcluded 拦截明确的私钥与凭据字段标志。任意正文仍可能含有敏感信息，不能据此承诺脱敏。
func BackupExcluded(data []byte) bool {
	if bytes.Contains(data, []byte("PRIVATE KEY-----")) || bytes.Contains(data, []byte("PRIVATE KEY BLOCK-----")) {
		return true
	}
	return bytes.IndexAny(data, ":=：") >= 0 && credentialField.Match(data)
}

// AllowedBackupPath 复核清单或保护历史的相对路径。仅判断类别，不据此打开文件。
func AllowedBackupPath(name string, attachments bool) bool {
	kind := backupKind(name)
	return kind == "markdown" || kind == "attachment" && attachments
}

// BackupRecord 对所有者已核准的逻辑记录生成稳定副本。字段里的引号和制表符会在 JSON
// 中被转义，必须再核一次还原后的字符串。混有受限内容时整项跳过，不截改原文。
func BackupRecord(value any) ([]byte, error) {
	data, err := json.Marshal(value, json.Deterministic(true))
	if err != nil {
		return nil, err
	}
	if BackupExcluded(data) {
		return nil, ErrBackupExcluded
	}
	if bytes.IndexByte(data, '\\') < 0 {
		return data, nil
	}
	dec := jsontext.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.ReadToken()
		if err == io.EOF {
			return data, nil
		}
		if err != nil {
			return nil, err
		}
		if tok.Kind() == '"' && BackupExcluded([]byte(tok.String())) {
			return nil, ErrBackupExcluded
		}
	}
}
