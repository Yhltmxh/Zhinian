package local

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"os"
	"path"
	"strings"
	"sync/atomic"
	"unicode/utf8"
)

// ErrReplacementChanged 表示原件或审阅依据发生变化，不得用相同决定继续提交。
var ErrReplacementChanged = errors.New("笔记、位置或审阅依据已变化，请重新核对")

// Replacement 绑定 library 已核实的一份修改。只有单文件隔离验证使用，不能代替授权。
type Replacement struct {
	// Operation 是这次替换的独立操作号。
	Operation string `json:"operation"`
	// Root 对应本次确认所针对的实际主库。
	Root string `json:"root"`
	// Note 是业务侧核对过的稳定标识，不能从任意正文直接采信。
	Note string `json:"note"`
	// Principal 标记作出决定的主体，不含个人姓名等原始资料。
	Principal string `json:"principal"`
	// Decision 是 library 对本次审阅与授权的记录号。
	Decision string `json:"decision"`
	// Path 仅限当前库中已发现的 Markdown 相对位置。
	Path string `json:"path"`
	// Before 同时限定原件身份和审阅时的全部字节。
	Before Baseline `json:"before"`
	// Digest 冻结确认过的最终文件摘要，不依赖调用方持有的切片。
	Digest string `json:"digest"`
}

// 每次恢复都需用业务决定和现场互相印证。不能用相同字节的新文件冒充实际替换结果。
type replacementRecord struct {
	// Schema 固定这次隔离验证所用的证据格式。
	Schema int `json:"schema"`
	// Write 在意图落盘后不再变化。
	Write Replacement `json:"write"`
	// Parents 包含整条目标目录链的组合身份。
	Parents string `json:"parents"`
	// Area 是本次独占私有历史目录的身份。
	Area string `json:"area"`
	// OldSize 限定旧版和系统实际备份的复读长度。
	OldSize int64 `json:"oldSize"`
	// Size 限定拟写原件和目标的复读长度。
	Size int64 `json:"size"`
	// Previous 对应保存的旧版副本，区别于原件和实际备份。
	Previous string `json:"previous"`
	// Proposal 对应不会移入主库的拟写副本。
	Proposal string `json:"proposal"`
	// Pending 仅在暂存身份核实后登记。
	Pending string `json:"pending,omitzero"`
	// State 准备时为空，尝试替换和终态必须同时与快照代数吻合。
	State string `json:"state,omitzero"`
	// Capture 是系统捕获实际旧版的独立随机名。发布为 actual 时禁止覆盖。
	Capture string `json:"capture,omitzero"`
}

func validFingerprint(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil && value == strings.ToLower(value)
}

func (w Replacement) valid() bool {
	return allowedName(w.Operation) && allowedName(w.Note) && allowedName(w.Decision) && allowedName(w.Principal) &&
		DiscoverablePath(w.Path) && strings.EqualFold(path.Ext(w.Path), ".md") && validFingerprint(w.Root) &&
		validFingerprint(w.Before.Identity) && validFingerprint(w.Before.Digest) && validFingerprint(w.Digest) && w.Before.Digest != w.Digest
}

func (d *Data) saveReplacement(r replacementRecord, previous uint64) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = d.SaveSnapshot("replacements", r.Write.Operation, previous, b)
	return err
}

func (d *Data) readReplacement(id string) (replacementRecord, uint64, error) {
	snap, err := d.ReadSnapshot("replacements", id)
	if err != nil {
		return replacementRecord{}, 0, err
	}
	var r replacementRecord
	if json.Unmarshal(snap.Body, &r, json.RejectUnknownMembers(true)) != nil || r.Schema != 1 || !r.Write.valid() || r.Write.Operation != id ||
		r.Size <= 0 || r.Size > SnapshotLimit || r.OldSize < 0 || r.OldSize > SnapshotLimit || !validFingerprint(r.Parents) ||
		!validFingerprint(r.Area) || !validFingerprint(r.Previous) || !validFingerprint(r.Proposal) ||
		!r.validState(snap.Revision) {
		return replacementRecord{}, 0, ErrDamaged
	}
	return r, snap.Revision, nil
}

func captureName(name string) bool {
	return strings.HasPrefix(name, "B") && len(name) >= 27 && allowedName(name)
}

func (r replacementRecord) validState(rev uint64) bool {
	if rev < 3 && r.Capture != "" || r.Capture != "" && !captureName(r.Capture) {
		return false
	}
	if r.Pending == "" {
		return rev == 1 && r.State == "" || rev == 2 && (r.State == "abandoned" || r.State == "frozen")
	}
	if !validFingerprint(r.Pending) {
		return false
	}
	switch r.State {
	case "":
		return rev == 2
	case "attempt":
		return rev == 3 && r.Capture != ""
	case "stale", "frozen", "abandoned":
		return rev == 3 && r.Capture == "" || rev == 4 && r.Capture != ""
	case "applied":
		return rev == 4 && r.Capture != ""
	}
	return false
}

// 未核对完的操作继续占住旧位置、业务编号和原件身份，不能换个操作号覆盖。
func (d *Data) availableFor(ctx context.Context, w Replacement) error {
	ids, err := d.SnapshotIDs("replacements")
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	owners := make(map[string]bool, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		r, _, err := d.readReplacement(id)
		if err != nil {
			return err
		}
		// 已知丢失且已按目标冻结的历史不再阻止独立项，未知现场仍须阻断。
		owners[id] = r.State != "frozen"
		if strings.EqualFold(id, w.Operation) {
			return ErrReplacementChanged
		}
		if r.constrains(w) {
			if r.State == "frozen" {
				return ErrReplacementFrozen
			}
			if r.Write.Decision == w.Decision || r.State != "applied" && r.State != "abandoned" && r.State != "stale" {
				return ErrReplacementChanged
			}
		}
	}
	return d.checkHistory(ctx, owners)
}

// 系统替换后原暂存身份可能已经移入主库。即使它又被移动、改号，核对完成前仍受保护。
func (r replacementRecord) constrains(w Replacement) bool {
	old := r.Write
	return old.Before.Identity == w.Before.Identity || r.Pending == w.Before.Identity ||
		old.Root == w.Root && (old.Note == w.Note || strings.EqualFold(old.Path, w.Path))
}

// 现场存在且含准备或替换证据时，缺失意图不能解释成“从未写入”。只留下旧版、
// 拟写副本的目录可能是登记前中断，保留原处，不认领、不删除。
func (d *Data) checkHistory(ctx context.Context, owners map[string]bool) (err error) {
	h, err := d.area("history", false)
	var entries []fs.DirEntry
	if err == nil {
		defer func() { err = errors.Join(err, h.Close()) }()
		entries, err = fs.ReadDir(h.FS(), ".")
		if err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return errors.Join(ErrDamaged, err)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := entry.Name()
		if !entry.IsDir() {
			continue
		}
		if _, known := owners[id]; known {
			delete(owners, id)
			continue
		}
		work, err := childDir(h, id, false)
		if err != nil {
			return errors.Join(ErrDamaged, err)
		}
		names, err := fs.ReadDir(work.FS(), ".")
		if err = errors.Join(err, work.Close()); err != nil {
			return errors.Join(ErrDamaged, err)
		}
		for _, item := range names {
			// 包括系统已捕获旧版、还来不及发布为 actual 时的随机文件。
			if item.Name() != "previous" && item.Name() != "proposal" {
				return ErrDamaged
			}
		}
	}
	for _, required := range owners {
		if required {
			return ErrDamaged
		}
	}
	return ctx.Err()
}

func (s *editSite) remember(ctx context.Context, w Replacement, body []byte) (replacementRecord, error) {
	before, size, err := s.current()
	if err != nil || before != w.Before {
		return replacementRecord{}, errors.Join(ErrReplacementChanged, err)
	}
	previous, err := readPrivate(s.parent, s.name, size)
	if err != nil || digest(previous) != w.Before.Digest || !utf8.Valid(previous) || bytes.IndexByte(previous, 0) >= 0 {
		return replacementRecord{}, errors.Join(ErrReplacementChanged, err)
	}
	if err := ctx.Err(); err != nil {
		return replacementRecord{}, err
	}
	if err := s.history(w.Operation, true); err != nil {
		return replacementRecord{}, err
	}
	r := replacementRecord{Schema: 1, Write: w, Parents: s.parents, Area: s.area, OldSize: size, Size: int64(len(body))}
	if err := ctx.Err(); err != nil {
		return replacementRecord{}, err
	}
	r.Previous, err = s.writeVersion("previous", previous, w.Before.Digest)
	if err != nil {
		return replacementRecord{}, err
	}
	if err := ctx.Err(); err != nil {
		return replacementRecord{}, err
	}
	r.Proposal, err = s.writeVersion("proposal", body, w.Digest)
	return r, err
}

// StagedReplacement 只在准备它的当前实例存活期间可用，不能从磁盘重建成新的提交许可。
type StagedReplacement struct {
	vault  *Vault
	record replacementRecord
	// 调用方即使按值复制句柄，也不能复用已取消或已经结束的尝试。
	used *atomic.Bool
}

// StageReplacement 在同一数据根的提交锁内使用。library 必须先复查读写权、确认及取消。
// 只保存库外历史和准备文件，不修改笔记。同号重提须先核对已有现场。
func (v *Vault) StageReplacement(ctx context.Context, w Replacement, body []byte) (result *StagedReplacement, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !w.valid() || w.Root != v.Identity() || len(body) == 0 || len(body) > SnapshotLimit || !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 || digest(body) != w.Digest {
		return nil, ErrReplacementChanged
	}
	d := v.dir.data
	if err := d.availableFor(ctx, w); err != nil {
		return nil, err
	}
	s, err := v.noteSite(w.Path)
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, s.close())
		if err != nil {
			result = nil
		}
	}()
	r, err := s.remember(ctx, w, body)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := d.saveReplacement(r, 0); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if actual, _, err := s.current(); err != nil || actual != w.Before {
		return nil, errors.Join(ErrReplacementChanged, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.Pending, err = s.writeVersion("pending", body, w.Digest)
	if err != nil {
		return nil, err
	}
	if err := d.saveReplacement(r, 1); err != nil {
		return nil, err
	}
	return &StagedReplacement{vault: v, record: r, used: new(atomic.Bool)}, ctx.Err()
}
