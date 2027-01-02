// Package policy 根据当前本机主体的决定核对操作权限，不从任务、配置或正文猜测授权。
package policy

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"os"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

// ErrDenied 表示没有对应操作、来源和内容的有效授权。
var ErrDenied = errors.New("当前操作未获授权")

// ErrConflict 表示决定键重用但参数不一致，或策略身份、修订与当前状态不符。
var ErrConflict = errors.New("授权记录已变化")

// ErrUnverified 表示授权存储不能可靠读取或更新，不能据旧许可继续。
var ErrUnverified = errors.New("暂时无法核实授权记录")

// Policy 由本机实例持有，撤销与最后一次权限检查共用同一个入口。
type Policy struct {
	data    *local.Data
	mu      *sync.Mutex
	now     func() time.Time
	collect map[string]intake
	// 只作本机查询的接收窗口，不能转成保存或派发许可。
	lookups map[string]lookupWindow
	initial string
	// 只签本进程展示过的模型预览，重启失效。不得和策略身份或服务凭据混用。
	simulationKey string
	// 在提交锁内记录本进程见过的最新时间。回拨期间暂停模型决定，不能延长已过期的记录。
	simulationTime time.Time
	// 只有本进程新批准的词表导出能开工一次，重启或终结后只保留核账依据。
	activeExport  string
	exportStarted bool
	// 权限修订变化会取消旧扫描、在途备份和词表暂存。
	scans map[context.Context]context.CancelFunc
}

// New 只绑定当前数据根，不创建默认授权。实例中各业务模块共用同一个 Policy。
func New(data *local.Data) *Policy {
	return &Policy{data: data, initial: sum([]byte(rand.Text())), simulationKey: rand.Text(), mu: data.CommitLock(), now: time.Now, collect: make(map[string]intake)}
}

// BoundTo 只确认执行者使用了同一数据根及提交锁，不替代具体的权限检查。
func (p *Policy) BoundTo(data *local.Data) bool {
	return p != nil && data != nil && p.data == data && p.mu == data.CommitLock()
}

// Action 是已实现的许可用途。未知动作一律拒绝。
type Action string

const (
	// Collect 只允许接收一次临时输入。
	Collect Action = "collect"
	// Store 只允许保存选定的本地原文。
	Store Action = "store"
	// Read 按来源、集合和记录分开核对本机阅读、主库检查或单个字段的词条用途。
	Read Action = "read"
	// Backup 仅授权单次备份到指定目录。两库和归档原文仍各需对应读权。
	Backup Action = "backup"
	// Export 只允许将一次已核对的词表版本发布到专用目录。
	Export Action = "export"
	// Revoke 使一个已有决定失效，不恢复更早的决定。
	Revoke Action = "revoke"
)

// LocalCommand 是当前本机用户的一次决定。由业务层从已核对的选择构造，不接受正文。
type LocalCommand struct {
	// RequestKey 每个决定使用独立的 32 位小写十六进制值，重交时原样保留。
	RequestKey string `json:"requestKey"`
	// ExpectedIdentity 绑定查看修订时的策略身份。不能按提交时的最新身份补填。
	ExpectedIdentity string `json:"expectedIdentity"`
	// ExpectedRevision 是操作前看到的策略修订，尚无决定时为 0。
	ExpectedRevision uint64 `json:"expectedRevision"`
	// Action 只允许一个用途，保存不含读取或外发。
	Action Action `json:"action"`
	// Source 指向当前支持的来源。撤销时不传。
	Source string `json:"source,omitzero"`
	// Collection 用稳定本地集合标识排除跨账号复用。撤销时不传。
	Collection string `json:"collection,omitzero"`
	// Records 绑定原文版本、库根身份、单项字段依据或整批词条结果指纹。采集与撤销时为空。
	Records []string `json:"records,omitzero"`
	// LegacyChatKind 只用于核对旧版签收的原始字节，不再用于建会话或判定权限。
	LegacyChatKind string `json:"chatKind,omitzero"`
	// ChatMode 只在建立会话时固定运行模式。空值沿用原演示。
	ChatMode string `json:"chatMode,omitzero"`
	// WordInput 仅在批准词条结果时，另绑定这次选择和各个用途许可。不得混入稳定结果键。
	WordInput string `json:"wordInput,omitzero"`
	// Intake 是从预检发起永久保存时消费过的接收许可，重交不能更换清单。
	Intake string `json:"intake,omitzero"`
	// IMEVersion 为词表保存、阅读或导出的具体版本。原文范围仍由 Records 绑定。
	IMEVersion uint64 `json:"imeVersion,omitzero"`
	// IMEOrigins 绑定建议、派生行或待办确认的非正文索引，防止从清单篡改出处和回执。
	IMEOrigins string `json:"imeOrigins,omitzero"`
	// Export 仅供词表导出，禁止与其他用途混用。
	Export *IMEExportScope `json:"export,omitzero"`
	// Backup 只在批准本次手动备份时给出，和普通材料清单互斥。
	Backup *BackupScope `json:"backup,omitzero"`
	// Assignment 只在手动归类时引用由归档模块保存的不可变记录。
	Assignment *Assignment `json:"assignment,omitzero"`
	// Rule 仅限从已读版本设定的始终只归档范围。
	Rule *Rule `json:"rule,omitzero"`
	// Simulation 沿用原存储字段，保存核对范围与期限。仅 Outbound 允许正式派发。
	Simulation *simulationScope `json:"simulation,omitzero"`
	// Retry 仅在用户确认重复调用风险后关联本组失败或结果无法取回的证据。
	Retry string `json:"retry,omitzero"`
	// Grant 在撤销或移除规则时给出对应的原决定号。
	Grant string `json:"grant,omitzero"`
}

// Receipt 返回决定身份、当前修订和显式撤销状态，不包含原始命令。
type Receipt struct {
	// ID 为原决定标识，不能用它代替权限核对。
	ID string `json:"id"`
	// Revision 是当初生效时的修订，重交不变。
	Revision uint64 `json:"revision"`
	// Current 是返回时的最新策略修订。
	Current uint64 `json:"current"`
	// Revoked 表示已显式撤销。未撤销不代表尚未过期、未消费或仍可使用，执行前必须重新核对。
	Revoked bool `json:"revoked"`
}

// Access 由执行者在接收、读取或落盘前从实际对象构造。
type Access struct {
	// Grant 绑定本次冻结的许可。词表和目录必须带号，仅归档浏览可按当前读权省略。
	Grant string
	// Action 确定用途，不能用存储授权核对阅读。
	Action Action
	// Source 来自已核对的来源身份。
	Source string
	// Collection 指向当时的本地集合，不能使用可改的标题。
	Collection string
	// Record 是本次操作内容的摘要，接收前为空。
	Record string
}

type entry struct {
	// Command 只保留授权所需的来源、版本指纹和请求条件。
	Command LocalCommand `json:"command"`
	// Hash 是完整命令摘要，不以相同目标代替同一决定。
	Hash string `json:"hash"`
	// Time 是决定生效的 UTC 时刻，不用于排列先后。
	Time time.Time `json:"time"`
}

type decisions struct {
	// Schema 未知时拒绝读取和续写。
	Schema int `json:"schema"`
	// Namespace 是首次初始化时生成的随机标识，须与独立保存的身份一致。
	Namespace string `json:"namespace"`
	// Entries 按修订顺序保存。撤销也作为独立决定保留。
	Entries []entry `json:"entries"`
}

var keyPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)
var versionPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func sum(b []byte) string {
	digest := sha256.Sum256(b)
	return hex.EncodeToString(digest[:])
}

func (d decisions) grantID(key string) string {
	return "G" + sum([]byte(d.Namespace+"\x00local\x00"+key))
}

func (c LocalCommand) hash() string {
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return sum(b)
}

var chatCollection = regexp.MustCompile(`^set-[1-9][0-9]{0,3}$`)

// KnownSource 仅接受可导入会话的来源和规范集合名。匹配成功不表示获准操作。
func KnownSource(source, collection string) bool {
	return source == "example" && collection == "sample" || source == "chatgpt" && chatCollection.MatchString(collection)
}

func (c LocalCommand) valid() bool {
	if c.LegacyChatKind != "" && (c.LegacyChatKind != "dictionary" || c.Source != "chat" || c.Action != Store) {
		return false
	}
	if c.ChatMode != "" && (c.Source != "chat" || c.Action != Store || c.ChatMode != "local" && c.ChatMode != "isolated" && c.ChatMode != "live") {
		return false
	}
	if !keyPattern.MatchString(c.RequestKey) || c.IMEVersion != 0 && c.Source != "ime" {
		return false
	}
	if c.Retry != "" && (!c.Action.dispatch() || !versionPattern.MatchString(c.Retry)) {
		return false
	}
	if c.Source == "ime-result" && !versionPattern.MatchString(c.WordInput) || c.Source != "ime-result" && c.WordInput != "" {
		return false
	}
	if c.IMEOrigins != "" && (c.Source != "ime" || c.Action != Store || !versionPattern.MatchString(c.IMEOrigins)) {
		return false
	}
	if c.Intake != "" && c.Action != Store {
		return false
	}
	if c.Action == Simulate || c.Action.dispatch() || c.Simulation != nil {
		return c.validSimulation()
	}
	if c.Action == Export || c.Export != nil {
		return c.validExport()
	}
	if c.Action == Classify || c.Assignment != nil {
		return c.validClassification()
	}
	if c.Action == ArchiveOnly || c.Rule != nil {
		return c.Action == ArchiveOnly && c.Rule != nil && c.Rule.valid(c.Source, c.Collection) && c.Backup == nil && c.Grant == "" && len(c.Records) == 1 && versionPattern.MatchString(c.Records[0])
	}
	if c.Backup != nil || c.Action == Backup {
		return c.Action == Backup && c.Backup != nil && c.Backup.valid() && c.Source == "" && c.Collection == "" && len(c.Records) == 0 && c.Grant == ""
	}
	if c.Action.ends() {
		return c.Source == "" && c.Collection == "" && len(c.Records) == 0 && c.Grant != ""
	}
	// 会话在两库外按模式隔离。存储与阅读分开决定，均不能给发送授权。
	if c.Source == "chat" {
		return (c.Action == Collect || c.Action == Store || c.Action == Read) && c.Collection == "offline" && c.Grant == "" && c.Intake == "" && len(c.Records) == 1 && versionPattern.MatchString(c.Records[0])
	}
	// 词表不加入归档 KnownSource。保存限定到一次已消费的接收，读取另核对应版本。
	if c.Source == "ime" {
		if c.Collection != "personal" || c.Grant != "" {
			return false
		}
		if c.Action == Collect {
			return len(c.Records) == 0 && c.IMEVersion == 0
		}
		return c.IMEVersion > 0 && len(c.Records) == 1 && versionPattern.MatchString(c.Records[0]) && (c.Action == Store && c.Intake != "" || c.Action == Read)
	}
	// 一批合格结果一次决定，不能借用词表、临时上传或原件的决定。
	if c.Source == "ime-result" {
		return (c.Action == Store || c.Action == Read) && c.Intake == "" && c.Grant == "" &&
			(c.Collection == "local" || c.Collection == "sample" || c.Collection == "offline" || c.Collection == "live") && len(c.Records) == 1 && versionPattern.MatchString(c.Records[0])
	}
	// 单个显式属性的词条用途独立撤销，不能借目录读权或同文本的另一项代替。
	if c.Source == "ime-note" {
		return c.Action == Read && c.Grant == "" && (c.Collection == "title" || c.Collection == "tag") && len(c.Records) == 1 && versionPattern.MatchString(c.Records[0])
	}
	if c.Source == "markdown" {
		return c.Action == Read && c.Grant == "" && (c.Collection == "vault" || c.Collection == "sources") &&
			len(c.Records) == 1 && versionPattern.MatchString(c.Records[0])
	}
	if !KnownSource(c.Source, c.Collection) || c.Grant != "" {
		return false
	}
	if c.Action == Collect {
		return len(c.Records) == 0
	}
	if (c.Action != Store && c.Action != Read) || len(c.Records) == 0 || len(c.Records) > 1000 {
		return false
	}
	seen := make(map[string]bool, len(c.Records))
	for _, item := range c.Records {
		if !versionPattern.MatchString(item) || seen[item] {
			return false
		}
		seen[item] = true
	}
	return true
}

// 有效性按决定顺序计算。撤销目标必须真实存在且未撤销，不能撤销一条撤销来复活授权。
func (d decisions) revoked(id string) bool {
	for _, e := range d.Entries {
		if e.Command.Action.ends() && e.Command.Grant == id {
			return true
		}
	}
	return false
}

func (d decisions) canRevoke(id string, action Action) bool {
	for _, e := range d.Entries {
		approval := d.grantID(e.Command.RequestKey)
		if e.Command.Simulation != nil && e.Command.Simulation.Stage && ResponseGrant(approval) == id {
			return action == Revoke && !d.revoked(id)
		}
		if approval == id {
			return action.canEnd(e.Command.Action) && !d.revoked(id)
		}
	}
	return false
}

// 在短锁内从最新一代重新核对所有决定。损坏时不能回退到撤销前的一代。
func (p *Policy) load() (decisions, error) {
	snapshot, err := p.data.ReadSnapshot("policy", "local")
	marker, markerErr := p.data.ReadSnapshot("identity", "policy")
	if errors.Is(err, os.ErrNotExist) && errors.Is(markerErr, os.ErrNotExist) {
		if p.initial == "" {
			return decisions{}, ErrUnverified
		}
		return decisions{Schema: 1}, nil
	}
	var d decisions
	if err != nil || json.Unmarshal(snapshot.Body, &d, json.RejectUnknownMembers(true)) != nil || d.Schema != 1 || !versionPattern.MatchString(d.Namespace) || uint64(len(d.Entries))+1 != snapshot.Revision {
		return decisions{}, ErrUnverified
	}
	// 一旦见过落盘的授权表，当前进程便不再允许以空白身份接收决定。
	p.initial = ""
	// 初始化时先写空表，后写身份。只有尚无决定的空表允许在重启后补完初始化。
	if len(d.Entries) == 0 && errors.Is(markerErr, os.ErrNotExist) {
		return d, nil
	}
	var namespace string
	if markerErr != nil || marker.Revision != 1 || json.Unmarshal(marker.Body, &namespace) != nil || namespace != d.Namespace {
		return decisions{}, ErrUnverified
	}
	active := make(map[string]Action, len(d.Entries))
	intakes := make(map[string]LocalCommand)
	chatModes := make(map[string]string)
	wordResults := make(map[string]bool)
	imeRecords := make(map[string]uint64)
	imeReads := make(map[string]string)
	for i, e := range d.Entries {
		c := e.Command
		id := d.grantID(c.RequestKey)
		if _, exists := active[id]; exists || c.ExpectedIdentity != d.Namespace || c.ExpectedRevision != uint64(i) || e.Time.IsZero() || !c.valid() || e.Hash == "" || e.Hash != c.hash() {
			return decisions{}, ErrUnverified
		}
		if c.Simulation != nil && !c.Simulation.validAt(e.Time) {
			return decisions{}, ErrUnverified
		}
		if c.Source == "chat" && c.Action == Store {
			if mode, exists := chatModes[c.Records[0]]; exists && mode != c.ChatMode {
				return decisions{}, ErrUnverified
			}
			chatModes[c.Records[0]] = c.ChatMode
		}
		if c.Source == "ime-result" {
			key := c.Collection + c.Records[0]
			if c.Action == Read && !wordResults[key] {
				return decisions{}, ErrUnverified
			}
			wordResults[key] = true
		}
		if c.Source == "ime" && c.IMEVersion > 0 {
			if c.Action == Store {
				if imeRecords[c.Records[0]] != 0 {
					return decisions{}, ErrUnverified
				}
				imeRecords[c.Records[0]] = c.IMEVersion
			} else if imeRecords[c.Records[0]] != c.IMEVersion {
				return decisions{}, ErrUnverified
			}
		}
		if c.Action == Read && c.Source == "ime" {
			imeReads[c.Records[0]] = id
		}
		if c.Action == Export && !c.exportReadable(func(record string) string {
			prior := imeReads[record]
			if active[prior] != Read {
				return ""
			}
			return prior
		}) {
			return decisions{}, ErrUnverified
		}
		if c.Intake != "" {
			origin, ok := intakes[c.Intake]
			if !ok || active[c.Intake] != Collect || origin.Source != c.Source || origin.Collection != c.Collection {
				return decisions{}, ErrUnverified
			}
			delete(intakes, c.Intake)
		}
		if c.Action == Collect {
			intakes[id] = c
		}
		if c.Action.ends() {
			if !c.Action.canEnd(active[c.Grant]) {
				return decisions{}, ErrUnverified
			}
			active[c.Grant] = ""
		}
		if c.Simulation != nil && c.Simulation.Stage {
			// 同一份签收原子保存两个许可。两种撤销各消耗一次依据，不能撤销一项后连带丢失另一项。
			response := ResponseGrant(id)
			if _, duplicate := active[response]; duplicate {
				return decisions{}, ErrUnverified
			}
			active[response] = Store
		}
		active[id] = c.Action
	}
	return d, nil
}

// 第一条授权生效前，先把独立身份与空表落稳。任一部分丢失都不能据旧请求重建权限。
func (p *Policy) initialize(d *decisions) error {
	if d.Namespace == "" {
		d.Namespace = p.initial
		if d.Namespace == "" {
			return ErrUnverified
		}
		b, err := json.Marshal(d)
		if err != nil {
			return ErrUnverified
		}
		if _, err := p.data.SaveSnapshot("policy", "local", 0, b); err != nil {
			return ErrUnverified
		}
		p.initial = ""
	}
	if marker, err := p.data.ReadSnapshot("identity", "policy"); err == nil {
		var namespace string
		if marker.Revision != 1 || json.Unmarshal(marker.Body, &namespace) != nil || namespace != d.Namespace {
			return ErrUnverified
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return ErrUnverified
	}
	b, err := json.Marshal(d.Namespace)
	if err != nil {
		return ErrUnverified
	}
	if _, err := p.data.SaveSnapshot("identity", "policy", 0, b); err != nil {
		return ErrUnverified
	}
	return nil
}

// Head 是提交一次决定的两个前置条件，调用方须一起取得和回传。
type Head struct {
	// Identity 区分不同数据根和完全丢失后重新初始化的授权表。
	Identity string `json:"identity"`
	// Revision 是当前身份下最后一次决定的序号。
	Revision uint64 `json:"revision"`
}

// Head 返回当前已核实的策略身份与修订，首次决定前不落盘。
func (p *Policy) Head() (Head, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	d, err := p.load()
	if err != nil {
		return Head{}, err
	}
	return p.head(d), nil
}

func (p *Policy) head(d decisions) Head {
	identity := d.Namespace
	if identity == "" {
		identity = p.initial
	}
	return Head{Identity: identity, Revision: uint64(len(d.Entries))}
}

// Decide 将本机决定、修订与去重回执同时持久化。布尔值只在本次新决定落盘时为真。
// 保存不明时重交原键原参，返回原修订与最新撤销状态。身份缺失或变更须重新查看并决定，不能换身份重交。
func (p *Policy) Decide(ctx context.Context, c LocalCommand) (Receipt, bool, error) {
	// 模型决定只能在持有原件且复核本进程预览的专门入口建立。
	if c.LegacyChatKind != "" || c.Action == Simulate || c.Action.dispatch() || c.Simulation != nil {
		return Receipt{}, false, ErrDenied
	}
	return p.decide(ctx, c, nil)
}

// 模型批准沿用完整的去重和撤销机制。只有新决定才需要仍可使用的预览。
func (p *Policy) decide(ctx context.Context, c LocalCommand, simulation *simulationDecision) (Receipt, bool, error) {
	if c.Assignment != nil {
		assignment := *c.Assignment
		c.Assignment = &assignment
	}
	if c.Rule != nil {
		rule := *c.Rule
		c.Rule = &rule
	}
	if c.Export != nil {
		scope := *c.Export
		scope.Target.Trail = slices.Clone(c.Export.Target.Trail)
		c.Export = &scope
	}
	if c.Backup != nil {
		scope := *c.Backup
		c.Backup = &scope
	}
	c.Records = slices.Clone(c.Records)
	if len(c.Records) == 0 {
		c.Records = nil
	}
	if !keyPattern.MatchString(c.RequestKey) {
		return Receipt{}, false, ErrDenied
	}
	hash := c.hash()
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Receipt{}, false, err
	}
	d, err := p.load()
	if err != nil {
		return Receipt{}, false, err
	}
	rev := uint64(len(d.Entries))
	id := d.grantID(c.RequestKey)
	for i, e := range d.Entries {
		if e.Command.RequestKey != c.RequestKey {
			continue
		}
		if simulation != nil {
			// 原键只核账。模型配置可能已变，按原记录重算命令，仍须核实当下原件与用途。
			if !simulation.sameReceipt(c, e) {
				return Receipt{}, false, ErrConflict
			}
			if !simulation.plan.Valid(p.status(d)) {
				return Receipt{}, false, ErrDenied
			}
		} else if e.Hash != hash {
			return Receipt{}, false, ErrConflict
		}
		return Receipt{ID: id, Revision: uint64(i) + 1, Current: rev, Revoked: d.revoked(id)}, false, nil
	}
	// 只有原件依据时仅可查账。未命中旧键不能继续签发。
	if simulation != nil && simulation.plan.template == "" {
		return Receipt{}, false, ErrConflict
	}
	if rev != c.ExpectedRevision || c.ExpectedIdentity != p.head(d).Identity {
		return Receipt{}, false, ErrConflict
	}
	if hash == "" || !c.valid() || (c.Action.ends() && !d.canRevoke(c.Grant, c.Action)) {
		return Receipt{}, false, ErrDenied
	}
	if c.Source == "chat" && c.Action == Store {
		// 重授保存不能把原会话及其已有读权转到另一种运行模式。
		if mode, exists := p.status(d).chatModes[c.Records[0]]; exists && mode != c.ChatMode {
			return Receipt{}, false, ErrConflict
		}
	}
	if c.Source == "ime" && c.IMEVersion > 0 {
		// 核对保存依据，撤销保存不会擦除旧版本或自动撤回单独授予的读权。
		var saved uint64
		for _, e := range d.Entries {
			past := e.Command
			if past.Source == "ime" && past.Action == Store && past.Records[0] == c.Records[0] {
				saved = past.IMEVersion
				break
			}
		}
		if c.Action == Store && saved != 0 || c.Action != Store && saved != c.IMEVersion {
			return Receipt{}, false, ErrDenied
		}
		if c.Action == Export && !c.exportReadable(p.status(d).imeRead) {
			return Receipt{}, false, ErrDenied
		}
	}
	if c.Source == "ime-result" && c.Action == Read {
		// 阅读和保存分别确认。已经保存的历史内容不会因撤销保存自动删除。
		if _, saved := p.status(d).ResultStore(c.Collection, c.Records[0]); !saved {
			return Receipt{}, false, ErrDenied
		}
	}
	if c.Action == ArchiveOnly || c.Action == Classify {
		status := p.status(d)
		if status.ReadGrant(c.Source, c.Collection, c.Records[0]) == "" {
			return Receipt{}, false, ErrDenied
		}
		for _, limit := range status.Restrictions {
			if c.Rule != nil && limit.Rule == *c.Rule {
				return Receipt{}, false, ErrConflict
			}
		}
	}
	if c.Backup != nil && !c.Backup.readable(p.status(d)) {
		return Receipt{}, false, ErrDenied
	}
	if c.Intake != "" && !p.liveSelection(d, c) {
		return Receipt{}, false, ErrDenied
	}
	if rev == 0 {
		if err := p.initialize(&d); err != nil {
			return Receipt{}, false, err
		}
		id = d.grantID(c.RequestKey)
	}
	if simulation != nil {
		if simulation.scope != simulation.plan.Digest() {
			return Receipt{}, false, ErrConflict
		}
		status := p.status(d)
		if err := p.checkPreview(status, simulation.plan, simulation.ticket, p.now()); err != nil {
			return Receipt{}, false, err
		}
		if c.Action == Simulate && status.simulated[simulation.scope].Expires != 0 {
			return Receipt{}, false, ErrConflict
		}
	}
	now := p.now()
	if simulation != nil && (!p.observeSimulation(now) || !c.Simulation.validAt(now)) {
		return Receipt{}, false, ErrConflict
	}
	d.Entries = append(d.Entries, entry{Command: c, Hash: hash, Time: now.UTC()})
	b, err := json.Marshal(d)
	if err != nil {
		return Receipt{}, false, ErrUnverified
	}
	if err := ctx.Err(); err != nil {
		return Receipt{}, false, err
	}
	// 重交与撤销始终优先于容量拒绝，不允许新决定占用其余许可的撤销空间。
	if !c.Action.ends() && !d.fits(len(b)) {
		return Receipt{}, false, ErrCapacity
	}
	// 编码大快照也可能跨过期限。最后一次核实须早于中止其他在途操作。
	if simulation != nil {
		checked := p.now()
		if !p.observeSimulation(checked) || !c.Simulation.validAt(checked) {
			return Receipt{}, false, ErrConflict
		}
		if !simulation.plan.current() {
			return Receipt{}, false, ErrDenied
		}
	}
	// 即使落盘报错，也不能假定旧范围继续有效。先令在途处理停在下一项。
	p.activeExport = ""
	p.exportStarted = false
	for scan, cancel := range p.scans {
		cancel()
		delete(p.scans, scan)
	}
	if _, err := p.data.SaveSnapshot("policy", "local", rev+1, b); err != nil {
		return Receipt{}, false, ErrUnverified
	}
	if c.Action == Export {
		p.activeExport = id
	}
	if c.Action == Collect {
		// 临时接收许可不从磁盘恢复，丢失或过期时需用户重新决定。
		for k, window := range p.collect {
			if !now.Before(window.until) {
				delete(p.collect, k)
			}
		}
		p.collect[id] = intake{until: now.Add(15 * time.Minute)}
	}
	if c.Action == Revoke {
		delete(p.collect, c.Grant)
	}
	return Receipt{ID: id, Revision: rev + 1, Current: rev + 1}, true, nil
}

// Acquire 核实当前用途与实际版本。成功时由执行者在受控的读取或提交后立即调用返回的释放函数。
// 持有期间撤销不能越过该步骤，不等待用户、整次上传或慢解析。一次采集在准许接收时即消费。
func (p *Policy) Acquire(ctx context.Context, want Access) (func(), error) {
	p.mu.Lock()
	if err := p.authorize(ctx, want); err != nil {
		p.mu.Unlock()
		return nil, err
	}
	return p.mu.Unlock, nil
}

func (p *Policy) authorize(ctx context.Context, want Access) error {
	// 词表写入只能走专用的整批保存或导出复核。
	if (want.Source == "ime" || want.Source == "ime-result") && (want.Action == Store || want.Grant == "") {
		return ErrDenied
	}
	if (want.Action != Collect && want.Action != Store && want.Action != Read) || (want.Source == "markdown" || want.Source == "ime-note" || want.Source == "chat") && want.Grant == "" {
		return ErrDenied
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	d, err := p.load()
	if err != nil {
		return err
	}
	for _, e := range slices.Backward(d.Entries) {
		c := e.Command
		if c.Action == Revoke || c.Action != want.Action || c.Source != want.Source || c.Collection != want.Collection {
			continue
		}
		id := d.grantID(c.RequestKey)
		if want.Action == Collect {
			if id != want.Grant {
				continue
			}
			window := p.collect[id]
			// 会话的临时接收只覆盖指定会话的一句输入，不借用文件上传许可。
			if (want.Source == "chat" && !slices.Equal(c.Records, []string{want.Record})) || (want.Source != "chat" && want.Record != "") || window.used || !p.now().Before(window.until) || d.revoked(id) {
				return ErrDenied
			}
			window.used = true
			p.collect[id] = window
			return nil
		}
		if !slices.Contains(c.Records, want.Record) {
			continue
		}
		// 每个本机会话只认最近的保存决定，撤销后不能跳回更早的许可。
		if want.Action == Store && want.Source != "chat" && id != want.Grant {
			continue
		}
		// 浏览按对应版本的最近决定，不能因撤销新决定而回退到更早的读权。
		if (want.Grant != "" && want.Grant != id) || d.revoked(id) {
			return ErrDenied
		}
		return nil
	}
	return ErrDenied
}
