package local

import (
	"encoding/json/v2"
	"errors"
	"os"
	"slices"
)

// sourceAttempt 只证明同一操作已进入过发布流程。文件是否真正落盘仍由原回执判定。
type sourceAttempt struct {
	// Schema 固定标记格式。未知版本保留原件。
	Schema int `json:"schema"`
	// Stage 绑定第 2 代的意图、目录和暂存文件身份，不另存正文、路径或授权。
	Stage string `json:"stage"`
}

// 按暂存时的字段核对，已完成的回执仍能导出同一标记。
func (c creation) attempt() (sourceAttempt, error) {
	if c.File == "" {
		return sourceAttempt{}, ErrDamaged
	}
	c.Done, c.Decision = false, ""
	body, err := json.Marshal(c)
	if err != nil {
		return sourceAttempt{}, err
	}
	return sourceAttempt{Schema: 1, Stage: digest(body)}, nil
}

// 操作号也要在写入记录之外留痕。旧版本没有此标记，仍按既有证据核对。
// 只有明确获准的发布才可新建标记，不能在查进度时补造。标记存在但写入记录不明时禁止重建。
func (d *Data) sourceAttempt(operation string, c creation, begin bool) error {
	s, err := d.ReadSnapshot("sourceattempts", operation)
	missing := errors.Is(err, os.ErrNotExist)
	if missing && !begin {
		return nil
	}
	if err != nil && !missing {
		return ErrDamaged
	}
	expected, err := c.attempt()
	if err != nil {
		return err
	}
	if !missing {
		var saved sourceAttempt
		if s.Revision != 1 || json.Unmarshal(s.Body, &saved, json.RejectUnknownMembers(true)) != nil || saved != expected {
			return ErrDamaged
		}
		return nil
	}
	body, err := json.Marshal(expected)
	if err != nil {
		return err
	}
	_, err = d.SaveSnapshot("sourceattempts", operation, 0, body)
	return err
}

// SourceWriteIDs 枚举指定前缀的原文写入，空前缀查全部。发布尝试失去对应写入记录时
// 拒绝交付不完整的历史，不允许用剩余版本推断先前从未写入。
func (d *Data) SourceWriteIDs(prefix string) ([]string, error) {
	ids, err := d.SnapshotIDsWithPrefix("writes", prefix)
	if err != nil {
		return nil, err
	}
	attempts, err := d.SnapshotIDsWithPrefix("sourceattempts", prefix)
	if err != nil {
		return nil, err
	}
	for _, id := range attempts {
		if _, ok := slices.BinarySearch(ids, id); !ok {
			return nil, ErrDamaged
		}
	}
	return ids, nil
}
