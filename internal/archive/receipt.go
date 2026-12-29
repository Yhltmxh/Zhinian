package archive

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

// 这里只读取后台进度所需的记录字段。撤销保存或阅读权后仍可核对已经发生的操作，不能借此取得原话。
type confirmation struct {
	// Schema 限定此次读取的回执格式。
	Schema int `json:"schema"`
	// Ref 必须与任务中的会话及版本一致。
	Ref Ref `json:"ref"`
	// Write 用于核实是否为已签收的目标目录和原文操作。
	Write local.SourceWrite `json:"write"`
	// File 是已确认的单文件基线。
	File local.Baseline `json:"file"`
	// CompletedBy 明确哪次决定实际完成了交接。
	CompletedBy string `json:"completedBy"`
}

// Confirmed 只回答这次签收是否已经完成归档映射，不触碰资料库或返回原文。
// 已有其他决定的归档不能代替当前任务的进度。未确认不代表文件一定不存在。
func (a *Archive) Confirmed(ctx context.Context, r SaveRequest) (bool, error) {
	if !a.policy.BoundTo(a.data) {
		return false, ErrUnverified
	}
	ref, err := Identify(r.Input)
	if err != nil {
		return false, err
	}
	exists, err := a.policy.RecordedStore(ctx, ref.store(r.Grant, r.Input.Location))
	if err != nil || !exists {
		return false, err
	}
	s, err := a.data.ReadSnapshot("archive", ref.ID)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	var c confirmation
	if err != nil || json.Unmarshal(s.Body, &c) != nil || c.Schema != 1 || c.Ref.ID != ref.ID {
		return false, ErrUnverified
	}
	if c.CompletedBy != r.Grant {
		return false, nil
	}
	if s.Revision != 2 || c.Ref != ref || c.Write.Operation != ref.operation() || c.Write.Path != ref.path() ||
		c.Write.Root != r.Root || c.Write.Record != ref.Scope() || !hashID.MatchString(c.File.Identity) || !a.data.MatchesPublication(c.Write, c.File, markdown(r.Input, ref)) {
		return false, ErrUnverified
	}
	return true, nil
}
