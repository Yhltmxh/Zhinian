package local

import (
	"context"
	"encoding/hex"
	"strings"
)

// Published 是文件协议已核实的资料库新建事实。不能据此展示私有原话或修改文件。
type Published struct {
	// Create 冻结原始发布位置和业务引用。
	Create SourceWrite
	// File 标识当时实际落盘的文件及其完整摘要。
	File Baseline
}

// Publications 仅列已挂载资料库在私有区登记的发布回执，不访问归档证据和磁盘正文。
func (s *Sources) Publications(ctx context.Context) ([]Published, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ids, err := s.data.SnapshotIDs("writes")
	if err != nil {
		return nil, err
	}
	var result []Published
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c, err := s.data.savedCreation(id)
		if err != nil {
			return nil, ErrDamaged
		}
		if !c.Done || c.Create.Root != s.Identity() {
			continue
		}
		fields := c.File + c.Digest
		if _, err := hex.DecodeString(fields); err != nil || len(c.Digest) != 64 || strings.ToLower(fields) != fields ||
			!c.Create.valid(s) || c.Size <= 0 || c.Size > SnapshotLimit {
			return nil, ErrDamaged
		}
		result = append(result, Published{Create: c.Create, File: c.baseline()})
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return result, nil
}
