package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/archive"
	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ErrConflict 表示重用命令键却更改了参数，或操作所依据的修订已过时。
var ErrConflict = errors.New("命令与现有记录冲突，请重新查看")

// ErrInvalid 表示命令格式不合法，未开始执行。
var ErrInvalid = errors.New("请核对提交内容")

// ErrStorage 表示无法完成任务存取。保存状态不明时先查清单，不展示路径或内部文件名。
var ErrStorage = errors.New("无法核实任务状态，请检查本机存储后刷新任务列表")

// ErrIsolated 表示签收或进度无法核实。保留现有证据，不能按旧进度续办。
var ErrIsolated = errors.New("任务记录需要核对，已停止处理")

// ErrNotFound 用于不存在或不合法的任务 ID，不回显调用者提交的值。
var ErrNotFound = errors.New("找不到此任务")

// App 由进程持有。配对页面和本地调用者共享一个任务入口与提交锁。
type App struct {
	data     *local.Data
	policy   *policy.Policy
	archive  *archive.Archive
	previews map[string]*selection
	// imeDraft 仅持有当前授权修订上的单次接收。任一新的接收决定会令旧版本失效。
	imeDraft *imeSelection
	// maintenance 只保存当前会话最近一条限时拟改项，不占用整表预览。
	maintenance map[string]maintenanceDraft
	// imeProgress 在任务锁内标记审阅或导出记录的变动，防止读取笔记期间漏掉取消。
	imeProgress uint64
	// imeRowKey 专用于本次进程给可加入草稿的候选绑定出处。重启后旧凭据不可重放。
	imeRowKey string
	// imePin 串行化单篇定位。字段及结果授权还持有至本次策略决定完成，避免中止同键读取。
	// 先取 imePin 再取 mu 登记扫描、提交决定。等待和读取原件时不持有 mu。
	imePin sync.Mutex
	// 只在 mu 内核对模型设置和临时合成账号，不能用于传输。
	simulation model.Simulation
	// imeDemo 只由隔离试用入口启用，普通工作台无法提交或请求模拟回答。
	imeDemo bool
	// service 只在启动时装配，正式出口与合成试用、固定演示互斥。
	service *model.Official
	// trial 只能由离线测试程序在装配时指定。
	trial *model.Trial
	// transfer 只由隔离试用提供。离线测试可在启动前指定独立的计数替身和对应固定样本。
	transfer model.Transfer
	fixture  string
	// 模型等待期间只留可取消的上下文，不持有提交锁和笔记句柄。
	inFlight modelFlight
	// imeActive 只调度当前进程完成签收的单次导出。退出后按原证据核对，禁止重发。
	imeActive imeSlot
	// imeHold 仅在异常暂停标记落盘失败时保住本进程已发现的外改限制。
	imeHold string
	// imeSecret 用于本次启动内确认整对输出。发现目标不符后丢弃。
	imeSecret string
	// imeTargetID 是确认对应的目录号，核对已损坏记录时无需接触导出目标。
	imeTargetID string
	upload      activeUpload
	mu          sync.Mutex
	worker      context.CancelFunc
	scan        context.CancelFunc
	// importVersion 只在本实例内比较。持有 mu 时登记可能改变归档历史的交接。
	importVersion uint64
	// checkedReceipts 仅由唯一执行循环使用。启动后每个待核对的终态任务只查一轮。
	checkedReceipts map[string]bool
	// 只调度本进程签收的一次备份。重启按原回执核对，不自动重新复制。
	backup string
	// 备份区无法盘点或进度不明时停用该入口，其他已签收任务仍可执行。
	backupBlocked bool
	stopped       bool
	active        activeItem
	wake          chan struct{}
	// cleanup 只唤醒本机暂存核对。传输阻塞时不与任务唤醒争用同一条通知。
	cleanup chan struct{}
	// cleanupPending 只反映最近一次后台核对，不记录文件名或内容。
	cleanupPending bool
}

// New 在已独占的数据目录上装配当前用户的业务入口。目录由启动方管理。
func New(data *local.Data) *App {
	p := policy.New(data)
	return &App{
		data: data, policy: p, imeRowKey: rand.Text(), archive: archive.New(data, p),
		previews: make(map[string]*selection), wake: make(chan struct{}, 1), cleanup: make(chan struct{}, 1),
		checkedReceipts: make(map[string]bool),
	}
}

// NewIMEDemo 仅供显式启动的隔离实例。只为固定合成字段提供标为模拟的离线回答。
// 目录、词条用途、结果、词典版本和导出仍须分别判权。
func NewIMEDemo(data *local.Data) *App {
	a := New(data)
	a.imeDemo = true
	return a
}

// DemoCommand 提交内嵌的三条演示记录。入口不接收任意正文，也不接触两库。
type DemoCommand struct {
	// RequestKey 是用户此次决定生成的 32 位小写十六进制值，重交沿用。
	RequestKey string `json:"requestKey"`
	// Slow 为真时放慢演示，便于关页后核对后台进度。默认不延时。
	Slow bool `json:"slow"`
}

// Item 对应一条输入，顺序与签收时一致。
type Item struct {
	// Outcome 从 pending 进入 done、reused、failed 或 skipped，分别表示通过、重复、异常或跳过。
	// 归档的 failed/storage 在原交接核实后可补记为 done。
	Outcome string `json:"outcome"`
	// Reason 是安全的原因码。尚无原因时为空串，不能装入原文或系统错误。
	Reason string `json:"reason"`
}

// Job 是可公开给已配对当前用户的任务快照。查询或修改副本不影响执行。
type Job struct {
	// ID 来自当前主体及命令键，重连时只用它查询。
	ID string `json:"id"`
	// Revision 是持久化修订，从 1 开始。响应乱序时以修订较大者为准。
	Revision uint64 `json:"revision"`
	// Kind 为 demo 表示合成预检，import 表示已签收的原文归档。
	Kind string `json:"kind"`
	// State 为 queued、running、paused、completed 或 cancelled，暂停后须明确续办，结果逐项查看。
	State string `json:"state"`
	// WaitReason 仅暂停时给出共享障碍的原因码，不包含权限记录细节。
	WaitReason string `json:"waitReason,omitzero"`
	// Created 是首次持久签收时刻，以 UTC 表示。
	Created time.Time `json:"created"`
	// Updated 是最后一次落盘时刻，仅用于展示与排序。
	Updated time.Time `json:"updated"`
	// Items 是签收清单的有序进度，不包含命令键或输入正文。
	Items []Item `json:"items"`
}

// JobList 是当前数据根的任务清单，按签收时间倒序。
type JobList struct {
	// Jobs 只含可核对的记录，无任务时返回空数组。
	Jobs []Job `json:"jobs"`
	// Isolated 是无法确认身份或进度的任务数。不能据旧代恢复这些任务。
	Isolated int `json:"isolated"`
}

type jobRecord struct {
	// Schema 约束任务内部字段，独立于文件封装版本。只认 1。
	Schema int `json:"schema"`
	// RequestKey 与本机单一主体一起决定 ID，不能按会话令牌去重。
	RequestKey string `json:"requestKey"`
	// Hash 固定任务类别、参数和签收时的输入，不含执行进度。
	Hash string `json:"hash"`
	// Kind 是执行入口。未知种类保留原件，不派发。
	Kind string `json:"kind"`
	// Input 是演示输入或归档清单的不可变 JSON，续办时不可从新页面补填。
	Input jsontext.Value `json:"input"`
	// Material 保存归档待办和失败项的已选原话，交接成功或放弃后在新一代清除。
	Material []*archive.Input `json:"material,omitzero"`
	// Slow 固定首次签收时的演示速度。
	Slow bool `json:"slow"`
	// Created 只在接单时设置，重启不改变先后顺序。
	Created time.Time `json:"created"`
	// State 与 Items 同代提交，不能分别回退。
	State string `json:"state"`
	// Cancellations 与对应的跳过结果一起落盘，回执只在当前任务内重放。
	Cancellations []CancelCommand `json:"cancellations,omitzero"`
	// Holds 记录共享障碍暂停与明确续办的修订，重启后不自动解锁。
	Holds []hold `json:"holds,omitzero"`
	// Corrections 按修订顺序记录结束后从存储待核对改为已归档的项，每代一个，从 1 编号。
	Corrections []int `json:"corrections,omitzero"`
	// Items 的顺序及长度与本次输入绑定。
	Items []Item `json:"items"`
}

var commandKey = regexp.MustCompile(`^[0-9a-f]{32}$`)
var jobName = regexp.MustCompile(`^J[0-9a-f]{64}$`)

//go:embed testdata/example.json
var demoFixture jsontext.Value

func checksum(b []byte) string {
	value := sha256.Sum256(b)
	return hex.EncodeToString(value[:])
}

func jobID(key string) string {
	// A 只有当前本机用户。不同配对会话落在同一命名空间，断连不会变成第二次接单。
	return "J" + checksum([]byte("local\x00"+key))
}

func (r jobRecord) fingerprint() string {
	mode := "normal"
	if r.Slow {
		mode = "slow"
	}
	return checksum([]byte(r.Kind + "\x00" + mode + "\x00" + string(r.Input)))
}

func (r jobRecord) view(s local.Snapshot) Job {
	wait := ""
	if r.State == "paused" && len(r.Holds) > 0 {
		wait = r.Holds[len(r.Holds)-1].Reason
	}
	return Job{ID: jobID(r.RequestKey), Revision: s.Revision, Kind: r.Kind, State: r.State, WaitReason: wait,
		Created: r.Created, Updated: s.Updated, Items: slices.Clone(r.Items)}
}

// 文件校验不能证明任务语义有效。未知步骤、缺输入或处理顺序矛盾时禁止领取。
func (r jobRecord) valid(id string, revision uint64) bool {
	if r.Schema != 1 || !commandKey.MatchString(r.RequestKey) || id != jobID(r.RequestKey) ||
		r.Created.IsZero() || r.Hash != r.fingerprint() || !r.validInput() {
		return false
	}
	// 先按当前结果核对剩余输入，再还原当初结束那一代。原来的取消和暂停都不能移位。
	if len(r.Corrections) > 0 {
		if revision <= uint64(len(r.Corrections)) || !r.undoCorrections() {
			return false
		}
		revision -= uint64(len(r.Corrections))
	}
	// 每代按领取、处理一项、取消、暂停或续办回放。仅演示任务可重算分类，
	// 归档按已登记的结果核对状态机，校验过程不触发文件操作。
	if revision == 0 || revision > uint64(2+len(r.Items)+2*len(r.Holds)) || len(r.Cancellations) > len(r.Items) {
		return false
	}
	check := r
	check.State = "queued"
	check.Items = make([]Item, len(r.Items))
	for i := range check.Items {
		check.Items[i].Outcome = "pending"
	}
	decisions := r.Cancellations
	holds := r.Holds
	seen := map[string]bool{}
	for n := uint64(1); n < revision; n++ {
		if len(holds) > 0 {
			h := holds[0]
			switch {
			case h.Before == n:
				if r.Kind != "import" || check.State != "running" || h.Reason != "policy" {
					return false
				}
				check.State = "paused"
				if h.Continue == nil && h.Reconciled == 0 {
					// 未解除的暂停只能是最后一次，不能借用另一条续办命令。
					if len(holds) != 1 {
						return false
					}
					holds = holds[1:]
				}
				continue
			case h.Reconciled == n:
				i := nextItem(check.Items)
				if check.State != "paused" || h.Before >= n || i < 0 || r.Items[i] != (Item{Outcome: "done"}) {
					return false
				}
				check.record(i, r.Items[i])
				if h.Continue == nil {
					if len(holds) != 1 {
						return false
					}
					holds = holds[1:]
				}
				continue
			case h.Continue != nil && h.Continue.ExpectedRevision == n:
				key := h.Continue.RequestKey
				if check.State != "paused" || h.Before >= n || h.Reconciled >= n || seen[key] || !commandKey.MatchString(key) {
					return false
				}
				check.State = "running"
				seen[key] = true
				holds = holds[1:]
				continue
			}
		}
		if len(decisions) > 0 && decisions[0].ExpectedRevision == n {
			c := decisions[0]
			if !c.valid() || seen[c.RequestKey] || !check.skip(c) {
				return false
			}
			seen[c.RequestKey] = true
			decisions = decisions[1:]
			continue
		}
		switch check.State {
		case "queued":
			check.State = "running"
		case "running":
			i := nextItem(check.Items)
			if i < 0 {
				return false
			}
			if r.Kind == "demo" {
				check.record(i, inspectItem(check, i))
			} else {
				if !importResult(r.Items[i]) {
					return false
				}
				check.record(i, r.Items[i])
			}
		default:
			return false
		}
	}
	return len(holds) == 0 && len(decisions) == 0 && r.State == check.State && slices.Equal(r.Items, check.Items)
}

// load 每次从已核对的记录重新派生对外视图。异常不得按“新任务”处理。
func (a *App) load(id string) (jobRecord, Job, error) {
	if !jobName.MatchString(id) {
		return jobRecord{}, Job{}, ErrNotFound
	}
	s, err := a.data.ReadSnapshot("tasks", id)
	if errors.Is(err, os.ErrNotExist) {
		return jobRecord{}, Job{}, ErrNotFound
	}
	var r jobRecord
	if err != nil || json.Unmarshal(s.Body, &r, json.RejectUnknownMembers(true)) != nil || !r.valid(id, s.Revision) {
		return jobRecord{}, Job{}, ErrIsolated
	}
	if r.Kind == "import" {
		b, err := r.batch()
		if err != nil {
			return jobRecord{}, Job{}, ErrIsolated
		}
		// 能核实且与原决定矛盾时隔离。共享策略暂不可读时保留查询和暂停所需的信息，
		// 不据此继续写入。执行者在进入提交段前仍需核对当前许可。
		signed, err := a.policy.SignedStore(b.Grant, b.approval())
		if err == nil && !signed {
			return jobRecord{}, Job{}, ErrIsolated
		}
	}
	return r, r.view(s), nil
}

// save 在提交锁内保存完整的一代。文件错误只能转成安全原因，不能向调用者传出路径。
func (a *App) save(r jobRecord, revision uint64) (Job, error) {
	if r.Kind == "import" {
		r.Material = slices.Clone(r.Material)
		for i, item := range r.Items {
			if !item.needsMaterial() {
				r.Material[i] = nil
			}
		}
	}
	b, err := json.Marshal(r)
	if err != nil {
		return Job{}, ErrStorage
	}
	s, err := a.data.SaveSnapshot("tasks", jobID(r.RequestKey), revision, b)
	if errors.Is(err, local.ErrRevision) {
		return Job{}, ErrConflict
	}
	if errors.Is(err, local.ErrDamaged) {
		return Job{}, ErrIsolated
	}
	if err != nil {
		return Job{}, ErrStorage
	}
	// 取消也可能直接结束暂停的归档。单独唤醒后台查旧回执，不改变本次命令的返回值。
	if len(r.Corrections) == 0 && needsReceipts(r.Kind, r.State, r.Items) {
		a.notifyWorker()
	}
	return r.view(s), nil
}

// Submit 在请求仍有效时尝试签收演示预检。返回 ID 前输入、键、摘要和进度已一起落盘。
// 同一决定重交返回当前快照。保存结果不明时先查任务，不能另起新键自动重交。
func (a *App) Submit(ctx context.Context, cmd DemoCommand) (Job, error) {
	if !commandKey.MatchString(cmd.RequestKey) {
		return Job{}, ErrInvalid
	}
	input, err := json.Marshal([]jsontext.Value{demoFixture, demoFixture, jsontext.Value(`{"title":"缺少消息的合成记录"}`)})
	if err != nil {
		return Job{}, ErrStorage
	}
	r := jobRecord{Schema: 1, RequestKey: cmd.RequestKey, Kind: "demo", Input: input, Slow: cmd.Slow, State: "queued"}
	r.Hash = r.fingerprint()
	for range 3 {
		r.Items = append(r.Items, Item{Outcome: "pending"})
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return Job{}, ErrStopped
	}
	if err := ctx.Err(); err != nil {
		return Job{}, err
	}
	old, job, err := a.load(jobID(cmd.RequestKey))
	if err == nil {
		if old.Hash != r.Hash {
			return Job{}, ErrConflict
		}
		return job, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return Job{}, err
	}
	if a.backup != "" {
		return Job{}, ErrBackingUp
	}
	return a.enqueue(ctx, r)
}

// enqueue 仅在持有任务锁、已核实请求和去重键后调用。落盘后断连不会撤回签收。
func (a *App) enqueue(ctx context.Context, r jobRecord) (Job, error) {
	if err := ctx.Err(); err != nil {
		return Job{}, err
	}
	r.Created = time.Now().UTC()
	return a.enqueueProgress(r, 0)
}

// 签收或明确续办先持久化新的可执行进度，再唤醒后台。不得在回执前提前领取。
func (a *App) enqueueProgress(r jobRecord, prior uint64) (Job, error) {
	job, err := a.save(r, prior)
	if err == nil {
		a.notifyWorker()
	}
	return job, err
}

// 通知只负责唤醒。通知合并甚至丢失，下一轮仍能查到已签收记录。
func (a *App) notifyWorker() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// GetJob 按 ID 查询，不推动任务或重复提交。损坏项只返回隔离提示。
func (a *App) GetJob(id string) (Job, error) {
	_, j, err := a.load(id)
	return j, err
}

// Jobs 从持久签收重建清单，断连、重启和进程内通知丢失时仍可查询。
func (a *App) Jobs() (JobList, error) {
	return a.jobs(context.Background())
}

// 消息汇总可能在页面离开时中断，逐条读取前复核请求，已签收的后台任务不受影响。
func (a *App) jobs(ctx context.Context) (JobList, error) {
	ids, err := a.data.SnapshotIDs("tasks")
	if err != nil {
		return JobList{}, ErrStorage
	}
	var list JobList
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return JobList{}, err
		}
		j, err := a.GetJob(id)
		if err != nil {
			list.Isolated++
			continue
		}
		list.Jobs = append(list.Jobs, j)
	}
	slices.SortFunc(list.Jobs, func(a, b Job) int {
		if order := b.Created.Compare(a.Created); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	return list, nil
}
