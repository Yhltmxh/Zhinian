package local

import (
	"bytes"
	"context"
	"path"
	"strings"
	"unicode/utf8"
)

// MarkdownSet 在获准的根内仅保留本次检查到的内容，完成后即丢弃。
type MarkdownSet struct {
	// 只用于阻止借历史位置跳转至未经核实的文件。
	blocked map[string]bool
	// Files 是可读的 Markdown 当次快照，不直接返回给页面。
	Files []MarkdownFile `json:"-"`
	// Attachments 仅列其他普通文件的位置。
	Attachments []string `json:"-"`
	// Unread 包含附件和因大小、编码等被略过的普通文件身份，避免将仍在场的原件判作已移走。
	Unread []string `json:"-"`
	// Unavailable 保留失联、不可读或被目录占用的 Markdown 位置，避免把其他同名文件当成唯一目标。
	Unavailable []string `json:"-"`
	// Skipped 含目录枚举时排除的项，无法据此推断删除数量。
	Skipped int `json:"-"`
	// Ambiguous 沿用本次枚举的身份核对缺口，不包含普通点目录。
	Ambiguous bool `json:"-"`
}

// MarkdownFile 供库所有者核实位置和基线，不提供权限。
type MarkdownFile struct {
	// Path 保留枚举时的实际名字。
	Path string
	// Base 是按原始字节计算的版本。
	Base Baseline
	// Text 不改变编码、换行和空白。
	Text string
}

// Obstructed 只检查历史相对位置是否有未能进入的路径分量。
// 没有发现阻碍不代表目标存在或可供读写。
func (s MarkdownSet) Obstructed(previous string) bool {
	for p := previous; p != "." && p != "/"; p = path.Dir(p) {
		if s.blocked[FoldName(p)] {
			return true
		}
	}
	return false
}

// Markdown 在现有主库阅读范围内读取可核实的普通文本。
func (v *Vault) Markdown(ctx context.Context) (MarkdownSet, error) { return v.dir.Markdown(ctx) }

// Markdown 在已获准的库内检查 UTF-8 文本，不把其他常规文件读入内存。
func (s *libraryRoot) Markdown(ctx context.Context) (MarkdownSet, error) {
	inventory, err := s.Inventory(ctx)
	if err != nil {
		return MarkdownSet{}, err
	}
	result := MarkdownSet{Skipped: inventory.Skipped, Ambiguous: inventory.Ambiguous}
	result.blocked = make(map[string]bool, len(inventory.blocked))
	result.Unavailable = inventory.folders
	for _, name := range inventory.blocked {
		result.blocked[FoldName(name)] = true
		if strings.EqualFold(path.Ext(name), ".md") {
			result.Unavailable = append(result.Unavailable, name)
		}
	}
	// 先按枚举大小限制合计，避免读到一半才因整库过大失败。
	remaining := int64(128 << 20)
	var readable []LibraryFile
	for _, f := range inventory.Files {
		switch {
		case !strings.EqualFold(path.Ext(f.path), ".md"):
			result.Attachments = append(result.Attachments, f.path)
		case f.size > SnapshotLimit:
			result.Unavailable = append(result.Unavailable, f.path)
			result.Skipped++
		default:
			remaining -= f.size
			if remaining < 0 {
				return MarkdownSet{}, ErrScanLimit
			}
			readable = append(readable, f)
			continue
		}
		result.Unread = append(result.Unread, f.file.id())
	}
	for _, f := range readable {
		body, base, err := s.ReadFile(ctx, f)
		if err != nil {
			return MarkdownSet{}, err
		}
		if !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 {
			result.Skipped++
			result.Unavailable = append(result.Unavailable, f.path)
			result.Unread = append(result.Unread, base.Identity)
			continue
		}
		result.Files = append(result.Files, MarkdownFile{Path: f.path, Base: base, Text: string(body)})
	}
	if err := ctx.Err(); err != nil {
		return MarkdownSet{}, err
	}
	return result, nil
}

// SplitMarkdownHeader 只分离文件开头的完整属性区，不解释具体字段。没有结束标志时不能把里面的文字认作正文链接。
func SplitMarkdownHeader(text string) (fields, body string, ok bool) {
	text = strings.TrimPrefix(text, "\ufeff")
	first, rest, newline := strings.Cut(text, "\n")
	if strings.TrimSuffix(first, "\r") != "---" {
		return "", text, true
	}
	if !newline {
		return "", "", false
	}
	left := rest
	for len(rest)-len(left) <= 64<<10 {
		line, next, more := strings.Cut(left, "\n")
		if strings.TrimSuffix(line, "\r") == "---" {
			return rest[:len(rest)-len(left)], next, true
		}
		if !more {
			break
		}
		left = next
	}
	return "", "", false
}
