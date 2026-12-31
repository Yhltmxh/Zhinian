package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"strconv"
	"strings"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func wordDigest(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

// WordField 只供用户选择或核对一项显式属性。无法核清的属性没有选择号和文字。
type WordField struct {
	// Kind 标识单个 title 或 tag，标签顺序跟随原件。
	Kind string `json:"kind"`
	// ID 绑定本次目录许可、原件、位置、字段范围和实际字节。
	ID string `json:"id,omitzero"`
	// Text 不含界定标量的引号，字节不做清理或改写。
	Text string `json:"text,omitzero"`
	// Reason 区分缺失、复杂边界、链接或路径和超限。
	Reason string `json:"reason,omitzero"`
	// Grant 是该项当前的词条用途许可，未获准时为空。
	Grant string `json:"grant,omitzero"`
}

// WordSource 在一次操作内固定已读主库版本。每次移交或放弃时由调用方 Close。
type WordSource struct {
	file      *local.PinnedMarkdown
	policy    *policy.Policy
	directory policy.Access
	fields    []WordField
	// 只供本次处理构造稳定结果键，不承担授权作用。
	evidence map[string]string
}

// Valid 仅在当前持有期间核实原件。目录与用途许可仍须同时有效。
func (s *WordSource) Valid() bool { return s != nil && s.file.Valid() }

// Close 释放原件，之后的操作必须重新核实版本与权限。
func (s *WordSource) Close() {
	// 只读句柄已作废，不存在待刷写数据。释放失败也不能重试已交接的业务操作。
	_ = s.file.Close()
	s.evidence = nil
	s.fields = nil
}

// Directory 返回本次确已核实的目录阅读范围，供交接时与具体字段用途一并判权。
func (s *WordSource) Directory() policy.Access { return s.directory }

// Fields 从同次核验的字段标注用途，返回独立副本。可选不代表已经获准挑词。
func (s *WordSource) Fields(status policy.Status) []WordField {
	out := append([]WordField(nil), s.fields...)
	for i, f := range out {
		if f.ID != "" {
			out[i].Grant = status.ReadGrant("ime-note", f.Kind, f.ID)
		}
	}
	return out
}

// AllowField 仅从固定原件生成一条用途决定。位置变化或未知引用均不能授权。
func (s *WordSource) AllowField(ctx context.Context, cmd policy.LocalCommand, field string) (policy.Receipt, error) {
	for _, f := range s.fields {
		if f.ID != "" && f.ID == field && s.Valid() {
			// 决定还会核对预期修订，防止归还短锁到实际记录之间发生撤权。
			unlock, err := s.policy.Acquire(ctx, s.directory)
			if err != nil {
				return policy.Receipt{}, err
			}
			unlock()
			cmd.Source, cmd.Collection, cmd.Records = "ime-note", f.Kind, []string{f.ID}
			receipt, _, err := s.policy.Decide(ctx, cmd)
			return receipt, err
		}
	}
	return policy.Receipt{}, policy.ErrDenied
}

// PinWordSource 按 A-06 的主库选择号从保护记录定位单篇，绝不打开浏览器提供的路径。
// 固定失败时会在私有保护表登记失联，需重新发现并选择。原件始终只读。
// 文件与父目录的保护保持到调用方交接，期间不占用策略提交锁。
func (l *Library) PinWordSource(ctx context.Context, read, note string) (*WordSource, error) {
	if !l.policy.BoundTo(l.data) {
		return nil, policy.ErrDenied
	}
	v, err := l.data.OpenVault("")
	if err != nil {
		return nil, ErrUnavailable
	}
	directory := policy.Access{Action: policy.Read, Source: "markdown", Collection: "vault", Record: v.Identity(), Grant: read}
	scan, done, err := l.policy.BeginScan(ctx, directory)
	if err != nil {
		return nil, err
	}
	defer done()
	b, rev, err := l.loadBook(v.Identity())
	if err != nil {
		return nil, err
	}
	for index, item := range b.Files {
		if item.Missing || noteSelection(read, b.Root, item.Path, item.Seen) != note {
			continue
		}
		pin, text, err := v.PinMarkdown(scan, item.Path, item.Seen)
		if err != nil {
			if scan.Err() != nil {
				return nil, scan.Err()
			}
			// 记录已经观察到的中断，防止父目录移回后旧用途继续有效。不得用旧扫描覆盖较新保护记录。
			b.Files[index].Missing = true
			if item.Protection == "" {
				b.Files[index].Protection = "missing"
			}
			body, encodeErr := json.Marshal(b)
			if encodeErr != nil {
				return nil, ErrUnavailable
			}
			unlock, lockErr := l.policy.Acquire(scan, directory)
			if lockErr != nil {
				return nil, lockErr
			}
			defer unlock()
			if err := l.commitBook(b.Root, rev, body); err != nil {
				return nil, err
			}
			return nil, ErrChanged
		}
		s := &WordSource{file: pin, policy: l.policy, directory: directory, evidence: make(map[string]string)}
		for _, f := range wordFields(text) {
			field := WordField{Kind: f.kind, Text: f.text, Reason: f.reason}
			if f.reason == "" {
				if f.start < 0 || f.end > len(text) || f.start >= f.end || text[f.start:f.end] != f.text {
					s.Close()
					return nil, ErrChanged
				}
				field.ID = wordDigest(note, item.Key, item.Continuity, pin.Change(), f.kind, strconv.Itoa(f.start), strconv.Itoa(f.end), text[f.start:f.end])
				s.evidence[field.ID] = wordDigest(b.Root, item.Seen.Identity, item.Seen.Digest, f.kind, strconv.Itoa(f.start), strconv.Itoa(f.end), f.text)
			}
			s.fields = append(s.fields, field)
		}
		return s, nil
	}
	return nil, ErrChanged
}

// Evidence 只返回库、文件身份、整份版本、字段区间及原字节的摘要。未知或已释放时为空。
// 路径和临时选择会随移动或授权变化，不得参与步骤去重。
func (s *WordSource) Evidence(field string) string { return s.evidence[field] }
