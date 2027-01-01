package model

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"regexp"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

// ErrStorage 表示配置、尝试或回执无法核实。保留原件，不得按默认选项继续。
var ErrStorage = errors.New("模型记录需要核对")

// ErrConflict 表示依据已过期、提交参数改变或批准与尝试不符。
var ErrConflict = errors.New("模型记录或批准不匹配")

// Change 提交一次完整选择。版本与授权修订独立。
type Change struct {
	// RequestKey 同一次保存重交时保持不变。
	RequestKey string `json:"requestKey"`
	// ExpectedRevision 是查看时的配置修订。首次设置为零。
	ExpectedRevision uint64 `json:"expectedRevision"`
	// Profiles 不包含任何真实或模拟凭据。
	Profiles Profiles `json:"profiles"`
}

// Settings 是同一修订的独立副本。
type Settings struct {
	// Revision 初次保存前为零，此后每次保存递增。
	Revision uint64 `json:"revision"`
	// Profiles 首次设置前为空。旧版设置不符合本轮选项时也只提供原修订用于重新配置。
	Profiles *Profiles `json:"profiles"`
}

// 最近一次决定和完整设置同代落盘。上一代只用于核对快照连续性。
type record struct {
	// Schema 首版为 1，拒绝不能识别的版本。
	Schema int `json:"schema"`
	// Change 保留命令键和预期修订，供丢失响应后查询。
	Change Change `json:"change"`
}

var keyPattern = regexp.MustCompile("^[a-f0-9]{32}$")

func (c Change) valid() bool {
	_, err := c.Profiles.ForDictionary()
	return err == nil && c.ExpectedRevision < 1<<53-1 && keyPattern.MatchString(c.RequestKey)
}

// 快照只由 Save 产生。缺失 dictionary 或 expectedRevision 不得被解成主动恢复默认或首次保存。
func current(data *local.Data) (Settings, string, error) {
	s, err := data.ReadSnapshot("settings", "models")
	if errors.Is(err, os.ErrNotExist) {
		return Settings{}, "", nil
	}
	var r record
	if err != nil || json.Unmarshal(s.Body, &r, json.RejectUnknownMembers(true)) != nil ||
		r.Schema != 1 || !r.Change.valid() || s.Revision != r.Change.ExpectedRevision+1 {
		return Settings{}, "", ErrStorage
	}
	canonical, err := json.Marshal(r)
	if err != nil || !bytes.Equal(canonical, s.Body) {
		return Settings{}, "", ErrStorage
	}
	return Settings{Revision: s.Revision, Profiles: &r.Change.Profiles}, r.Change.RequestKey, nil
}

// Load 从当前数据目录读本地设置，不接触远端或凭据。
func Load(data *local.Data) (Settings, error) {
	v, _, err := current(data)
	// 旧版可填写本轮不接受的别名和端点。保留原修订供用户重配，不能回显或当作新预览的接收方。
	if v.Profiles != nil && !v.Profiles.selectable() {
		v.Profiles = nil
	}
	return v, err
}

// Save 只更新本机模型设置，不授权或探测服务。丢回执后可沿用原键查回最近一次保存。
// 即使文件提交返回错误也不能推断仍是旧版，须先重新读取。
func Save(ctx context.Context, data *local.Data, c Change) (Settings, error) {
	if c.Profiles.Dictionary != nil {
		v := *c.Profiles.Dictionary
		c.Profiles.Dictionary = &v
	}
	if !c.valid() || !c.Profiles.selectable() {
		return Settings{}, ErrInvalid
	}
	lock := data.CommitLock()
	lock.Lock()
	defer lock.Unlock()
	v, key, err := current(data)
	if err != nil {
		return Settings{}, err
	}
	if err := ctx.Err(); err != nil {
		return Settings{}, err
	}
	if key == c.RequestKey {
		if v.Revision == c.ExpectedRevision+1 && v.Profiles.same(c.Profiles) {
			return v, nil
		}
		return Settings{}, ErrConflict
	}
	if v.Revision != c.ExpectedRevision {
		return Settings{}, ErrConflict
	}
	raw, err := json.Marshal(record{Schema: 1, Change: c})
	if err != nil {
		return Settings{}, ErrInvalid
	}
	next, err := data.SaveSnapshot("settings", "models", c.ExpectedRevision, raw)
	if err != nil {
		return Settings{}, ErrStorage
	}
	return Settings{Revision: next.Revision, Profiles: &c.Profiles}, nil
}

func (p Profiles) same(other Profiles) bool {
	if p.Global != other.Global {
		return false
	}
	if p.Dictionary == nil || other.Dictionary == nil {
		return p.Dictionary == other.Dictionary
	}
	return *p.Dictionary == *other.Dictionary
}
