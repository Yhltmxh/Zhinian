package local

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"math"
	"os"
	"strings"
	"testing"
	"time"
)

// ErrDamaged 表示记录不再可信。保留双方原件，禁止从旧代续办或当作首次创建。
var ErrDamaged = errors.New("私有记录需要核对")

// ErrRevision 表示给出的修订不再是当前代。应重读状态，不自动重试旧操作。
var ErrRevision = errors.New("记录已变化")

// SnapshotLimit 是每份私有业务 JSON 的最大字节数。所有者须为必要的后续决定预留空间。
const SnapshotLimit = 8 << 20

// Snapshot 是已核对的一代私有文件。业务格式和执行许可仍由对应所有者核实。
type Snapshot struct {
	// Revision 从 1 开始递增，0 仅用于首次创建的预期值。
	Revision uint64
	// Updated 是保存时的 UTC 时间，仅用于展示。
	Updated time.Time
	// Body 是独立的 JSON 字节副本，最多 8 MiB，不向页面直接提供。
	Body []byte
}

// generation 连同区域与记录名计算摘要，防止把另一条记录当成本条继续执行。
type generation struct {
	// Schema 只认 1，未知格式不得覆盖。
	Schema int `json:"schema"`
	// Key 是区域名和记录 ID，以斜杠分隔，不用于打开路径。
	Key string `json:"key"`
	// Revision 用奇偶号选择文件，0 是未承载业务数据的起始代。
	Revision uint64 `json:"revision"`
	// Updated 是该代写入时刻，不参与版本排序。
	Updated time.Time `json:"updated"`
	// Previous 必须指向紧邻的上一代摘要。起始代为空。
	Previous string `json:"previous"`
	// Body 是业务所有者已编码的 JSON。只有起始代为 null。
	Body jsontext.Value `json:"body"`
}

type envelope struct {
	// Record 是参与校验的完整代，保留业务 JSON 的数字和字符串。
	Record jsontext.Value `json:"record"`
	// Sum 是 Record 的 SHA-256 小写十六进制，用于检出损坏，不授予权限。
	Sum string `json:"sum"`
}

func validFingerprint(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil && value == strings.ToLower(value)
}

func digest(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// SnapshotIDs 按名称列出已发布的私有记录，包括需要单独隔离的损坏项。
// 首次签收前的暂存目录不进入调度，调用者须逐条 ReadSnapshot。
func (d *Data) SnapshotIDs(area string) ([]string, error) {
	return d.SnapshotIDsWithPrefix(area, "")
}

// 仅枚举私有记录入口。由调用方决定遇到异常项时能否独立隔离。
func (d *Data) snapshotEntries(area string) (entries []fs.DirEntry, err error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	parent, err := d.area(area, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, parent.Close()) }()
	return fs.ReadDir(parent.FS(), ".")
}

// SnapshotIDsWithPrefix 只列指定组的记录。无关组的异常名称不影响当前组。
// 空前缀查整个区域，前缀只用于筛选，不能用于打开文件。
func (d *Data) SnapshotIDsWithPrefix(area, prefix string) (ids []string, err error) {
	if prefix != "" && !allowedName(prefix) {
		return nil, errUnsafe
	}
	entries, err := d.snapshotEntries(area)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".pending-") {
			continue
		}
		if !strings.HasPrefix(name, prefix) {
			if len(name) >= len(prefix) && strings.EqualFold(name[:len(prefix)], prefix) {
				return nil, ErrDamaged
			}
			continue
		}
		if !allowedName(name) {
			// 操作系统可能留下 desktop.ini 等普通文件，既不能读它们也不能让它们阻塞其他任务。
			if prefix == "" && entry.Type().IsRegular() {
				continue
			}
			return nil, ErrDamaged
		}
		ids = append(ids, name)
	}
	return ids, nil
}

// ReadSnapshot 只在两代连续且互相匹配时返回最新一代。
// os.ErrNotExist 仅表示记录目录不存在。目录存在但代丢失时返回 ErrDamaged。
func (d *Data) ReadSnapshot(area, id string) (s Snapshot, err error) {
	if !allowedName(id) {
		return s, errUnsafe
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	parent, err := d.area(area, false)
	if err != nil {
		return s, err
	}
	defer func() { err = errors.Join(err, parent.Close()) }()
	dir, err := childDir(parent, id, false)
	if err != nil {
		return s, err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	s, _, err = current(dir, area+"/"+id)
	return s, err
}

func slot(revision uint64) string {
	if revision%2 == 0 {
		return "0.json"
	}
	return "1.json"
}

func readSlot(dir *os.Root, key string, index uint64) (generation, string, error) {
	var g generation
	b, err := readPrivate(dir, slot(index), SnapshotLimit+1024)
	var e envelope
	strict := json.RejectUnknownMembers(true)
	if err != nil || json.Unmarshal(b, &e, strict) != nil || digest(e.Record) != e.Sum ||
		json.Unmarshal(e.Record, &g, strict) != nil || g.Key != key || g.Schema != 1 || g.Updated.IsZero() ||
		g.Revision%2 != index || len(g.Body) == 0 || len(g.Body) > SnapshotLimit ||
		(g.Body.Kind() == 'n') != (g.Revision == 0) || (g.Previous == "") != (g.Revision == 0) {
		return generation{}, "", ErrDamaged
	}
	return g, e.Sum, nil
}

func current(dir *os.Root, key string) (Snapshot, string, error) {
	a, ha, err := readSlot(dir, key, 0)
	if err != nil {
		return Snapshot{}, "", err
	}
	b, hb, err := readSlot(dir, key, 1)
	if err != nil {
		return Snapshot{}, "", err
	}
	if a.Revision > b.Revision {
		a, b, ha, hb = b, a, hb, ha
	}
	if a.Revision+1 != b.Revision || b.Previous != ha {
		return Snapshot{}, "", ErrDamaged
	}
	return Snapshot{Revision: b.Revision, Updated: b.Updated, Body: b.Body}, hb, nil
}

// SaveSnapshot 仅更新指定区域和 ID 的私有 JSON。expected 为 0 时必须是新记录。
// 同步和关闭成功后才发布。返回错误时先重读，不能据错误推断写入一定没有发生。
func (d *Data) SaveSnapshot(area, id string, expected uint64, body []byte) (Snapshot, error) {
	return d.saveSnapshot(area, id, expected, body, nil)
}

// SaveStagedResponse 只更新原尝试。写入未完成的正文随句柄关闭丢弃，
// 完整写入后若在轮换槽位前停机，重启只能按原文件身份和摘要清理。
// current 在持有私有区写锁、确认文件身份后执行，只可复核时限和取消，不得重入目录或等待。
// 返回 ErrStageExpired 时已拒绝发布并清理临时件，其他错误必须重新核对原件。
func (d *Data) SaveStagedResponse(id string, expected uint64, body []byte, current func() bool) (Snapshot, error) {
	if expected == 0 || !validFingerprint(id) || current == nil {
		return Snapshot{}, errUnsafe
	}
	return d.saveSnapshot("attempts", id, expected, body, current)
}

func (d *Data) saveSnapshot(area, id string, expected uint64, body []byte, canStage func() bool) (s Snapshot, err error) {
	if !allowedName(id) || expected == math.MaxUint64 || len(body) == 0 || len(body) > SnapshotLimit {
		return s, errUnsafe
	}
	// 和外层记录使用相同的 JSON 编码，消去包装空白，避免经浮点数重编码上游标识。
	body, err = json.Marshal(jsontext.Value(body))
	// 空切片可能被编成 null，不能让业务修订与第 0 代的保留值重合。
	if err != nil || len(body) > SnapshotLimit || jsontext.Value(body).Kind() == 'n' {
		return s, errUnsafe
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.observe != nil {
		defer func() {
			if err == nil {
				d.observe(area, s.Revision)
			}
		}()
	}
	parent, err := d.area(area, true)
	if err != nil {
		return s, err
	}
	defer func() { err = errors.Join(err, parent.Close()) }()
	key := area + "/" + id
	dir, err := childDir(parent, id, false)
	if errors.Is(err, os.ErrNotExist) {
		if expected != 0 {
			return s, ErrDamaged
		}
		return createSnapshot(parent, id, key, body)
	}
	if err != nil {
		return s, err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	prior, sum, err := current(dir, key)
	if err != nil {
		return s, err
	}
	if prior.Revision != expected {
		return s, ErrRevision
	}
	// 轮换更老的一格，已确认的当前代不动。替换前中断仍能查到完整的旧进度。
	write := replacePrivate
	if canStage != nil {
		write = func(dir *os.Root, name string, raw []byte) error {
			return replaceResponse(dir, key, name, raw, expected+1, d.observe, canStage)
		}
	}
	next, _, err := publish(dir, key, expected+1, sum, body, write)
	return next, err
}

func createSnapshot(parent *os.Root, id, key string, body []byte) (Snapshot, error) {
	// 第一代和不带正文的起始代一起发布。签收前进程被强停时，扫描不可能领到半对记录。
	tmp := ".pending-" + rand.Text()
	if err := parent.Mkdir(tmp, 0700); err != nil {
		return Snapshot{}, err
	}
	dir, err := parent.OpenRoot(tmp)
	if err != nil {
		return Snapshot{}, errors.Join(err, parent.Remove(tmp))
	}
	_, sum, err := publish(dir, key, 0, "", []byte("null"), replacePrivate)
	var s Snapshot
	if err == nil {
		s, _, err = publish(dir, key, 1, sum, body, replacePrivate)
	}
	err = errors.Join(err, dir.Close())
	if err == nil {
		err = parent.Rename(tmp, id)
	}
	if err != nil {
		return Snapshot{}, errors.Join(err, parent.RemoveAll(tmp))
	}
	return s, syncDirectory(parent)
}

func publish(dir *os.Root, key string, rev uint64, previous string, body []byte, write func(*os.Root, string, []byte) error) (Snapshot, string, error) {
	g := generation{Schema: 1, Key: key, Revision: rev, Updated: time.Now().UTC(), Previous: previous, Body: body}
	record, err := json.Marshal(g)
	if err != nil {
		return Snapshot{}, "", err
	}
	sum := digest(record)
	b, err := json.Marshal(envelope{Record: record, Sum: sum})
	if err == nil {
		err = write(dir, slot(rev), b)
	}
	if err != nil {
		return Snapshot{}, "", err
	}
	return Snapshot{Revision: rev, Updated: g.Updated, Body: body}, sum, nil
}

// ObserveTestCommits 仅在 Go 测试进程内设置当前实例的强停观测点。
// 回调在写锁内收到区域和代次，不能重入数据目录或阻塞。除发布完成外，
// 暂存正文还报告 attempts-writing（短写现场）和 attempts-sealed（发布前）。
func (d *Data) ObserveTestCommits(visit func(string, uint64)) {
	if !testing.Testing() {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.observe = visit
}
