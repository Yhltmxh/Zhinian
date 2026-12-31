package library

import "github.com/Yhltmxh/Zhinian/internal/policy"

// ModelProof 从仍固定的原件独立取得版本、字节和顺序。外层转交的字段仅用于核对，
// 不从页面或请求取原文摘要。许可号仍由 policy 在交付和决定前核实。
func (s *WordSource) ModelProof(fields []WordField) (policy.NoteProof, error) {
	if len(fields) == 0 || len(fields) > len(s.fields) {
		return policy.NoteProof{}, policy.ErrDenied
	}
	parts := make([]policy.NotePart, 0, len(fields))
	for _, f := range s.fields {
		if len(parts) == len(fields) {
			break
		}
		selected := fields[len(parts)]
		if f.ID == "" || selected.ID != f.ID {
			continue
		}
		f.Grant = selected.Grant
		if selected != f || f.Grant == "" {
			return policy.NoteProof{}, policy.ErrDenied
		}
		parts = append(parts, policy.NotePart{
			Read:    policy.Access{Action: policy.Read, Source: "ime-note", Collection: f.Kind, Record: f.ID, Grant: f.Grant},
			Version: s.Evidence(f.ID), Text: f.Text,
		})
	}
	if len(parts) != len(fields) {
		return policy.NoteProof{}, policy.ErrDenied
	}
	return policy.ProveNote(s.file, s.directory, parts)
}
