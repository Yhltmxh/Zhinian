package model

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 只有这三个计数能写入尝试。-1 为未知，-2 为已有矛盾证据，不能被下一次重复投递覆盖。
type reading struct {
	// Input 包含服务已计入的缓存部分。
	Input int64 `json:"input"`
	// Output 包含服务已计入的推理部分。
	Output int64 `json:"output"`
	// Total 为 -3 时服务给出了非法总数，不能按缺省值从明细求和。
	Total int64 `json:"total"`
}

func missingUsage() reading { return reading{-1, -1, -1} }

type protocolUsage struct {
	// Prompt 保留原始数字以区分未提供、明确零与非法类型。
	Prompt jsontext.Value `json:"prompt_tokens"`
	// Completion 同样不接受浮点数或字符串。
	Completion jsontext.Value `json:"completion_tokens"`
	// Total 仅在整个字段缺席时允许按协议相加。
	Total jsontext.Value `json:"total_tokens"`
}

func tokenValue(v jsontext.Value) int64 {
	if len(v) == 0 || v[0] < '0' || v[0] > '9' {
		return -1
	}
	n, err := strconv.ParseInt(string(v), 10, 64)
	if err != nil {
		return -1
	}
	return n
}

// 仅在协议适配处传入 usage 子对象。明细、金额、未知扩展和原报文都不落盘。
func usageOf(raw []byte) reading {
	var u protocolUsage
	if len(raw) > 8192 || json.Unmarshal(raw, &u) != nil {
		return missingUsage()
	}
	r := reading{tokenValue(u.Prompt), tokenValue(u.Completion), tokenValue(u.Total)}
	if len(u.Total) > 0 && r.Total == -1 {
		r.Total = -3
	}
	return r
}

// 先逐项合并证据，再判断跨项矛盾。若把中途的判断写回，迟到顺序会影响无关明细。
func (r reading) counts() reading {
	if r.Total == -3 {
		r.Total = -1
	} else if r.Total == -1 && r.Input >= 0 && r.Output >= 0 && r.Input <= math.MaxInt64-r.Output {
		r.Total = r.Input + r.Output
	}

	if r.Total >= 0 {
		// 只有本适配器承诺输入与输出可相加。相互矛盾时不能自行选择更像真的读数。
		if r.Input >= 0 && r.Output >= 0 && r.Input != r.Total-r.Output {
			return reading{-2, -2, -2}
		}
		if r.Input > r.Total {
			r.Input, r.Total = -2, -2
		}
		if r.Output > r.Total && r.Total >= 0 {
			r.Output, r.Total = -2, -2
		}
	}
	return r
}

func mergeCount(old, next int64) int64 {
	switch {
	case old == -3 && next == -1 || next == -3 && old == -1:
		return -3
	case old == -1 || old == -3:
		return next
	case next == -1 || next == -3 || old == next:
		return old
	default:
		return -2
	}
}

func (r reading) merge(other reading) reading {
	return reading{mergeCount(r.Input, other.Input), mergeCount(r.Output, other.Output), mergeCount(r.Total, other.Total)}
}

func (a attempt) usage() reading {
	if a.Tokens == nil {
		return missingUsage()
	}
	return *a.Tokens
}

// 来自同一次传输的迟到用量只能补原尝试。只改计数，不变更送达、业务结果或任务终态。
func supplementReceipt(ctx context.Context, d *local.Data, p *policy.Policy, plan policy.ModelPlan, c intent, usage []byte) error {
	// 暂存尚未清理时补记会重写整个快照，须与首份回执一样核实许可至发布时刻。
	// 若原权利已结束，仍允许补记不含正文的尝试。
	var current func() bool
	var release func()
	if stagedMode(c.Mode) && p.BoundTo(d) && c.Scope == plan.Digest() {
		current, release, _ = p.AcquireResponse(ctx, c.Approval, plan)
	}
	if release == nil {
		lock := d.CommitLock()
		lock.Lock()
		release = lock.Unlock
	}
	defer release()
	a, err := readAttempt(d, attemptID(c.Job))
	if err != nil {
		return err
	}
	if !a.Intent.same(c) || a.State == prepared || a.State == notSent {
		return ErrConflict
	}
	v := a.usage().merge(usageOf(usage))
	if v == a.usage() {
		return nil
	}
	if a.Response != "" && stagedMode(c.Mode) && (current == nil || !current()) {
		return ErrConflict
	}
	a.Tokens = &v
	_, err = commitAttempt(d, a, current)
	if errors.Is(err, local.ErrStageExpired) {
		// 已有完整回答只能由原任务或清理者撤下，不能因新的计数更改原送达结论。
		return ErrConflict
	}
	return err
}

// Count 汇总同一个维度，区分未知、零、冲突和上溢。
type Count struct {
	// Known 是非负十进制字符串，避免跨页面传输丢精度。全未知或上溢时为空。
	Known string `json:"known"`
	// Missing 仅计已进入送达核对但此项未知的尝试。
	Missing int `json:"missing"`
	// Conflicts 是 Missing 中有矛盾证据的次数。
	Conflicts int `json:"conflicts"`
	// Overflow 为真时没有可展示的合计，保留分项。
	Overflow bool `json:"overflow"`
}

func (c *Count) add(n int64) {
	if n < 0 {
		c.Missing++
		if n == -2 {
			c.Conflicts++
		}
		return
	}
	if c.Overflow {
		return
	}
	// 空字符串表示尚无已知项，从零累加。其他值只由下方 FormatInt 写入。
	old, _ := strconv.ParseInt(c.Known, 10, 64)
	if old > math.MaxInt64-n {
		c.Known = ""
		c.Overflow = true
		return
	}
	c.Known = strconv.FormatInt(old+n, 10)
}

// Totals 按唯一尝试计算，只是查询视图，不作为恢复或重发依据。
type Totals struct {
	// Count 是已接管或不能排除已接管的尝试数。
	Count int `json:"count"`
	// Uncertain 单列送达不明或仍在发送的次数。
	Uncertain int `json:"uncertain"`
	// Input 单独汇总已知输入。
	Input Count `json:"input"`
	// Output 单独汇总已知输出。
	Output Count `json:"output"`
	// Total 单独汇总已知总数，不跨不同尝试拼接明细。
	Total Count `json:"total"`
}

func (t *Totals) add(a attempt) {
	if a.State == prepared || a.State == notSent {
		return
	}
	t.Count++
	if a.State == unknown || a.State == sending {
		t.Uncertain++
	}
	u := a.usage().counts()
	t.Input.add(u.Input)
	t.Output.add(u.Output)
	t.Total.add(u.Total)
}

// ModelUsage 按登记模型的展示标识分组。不同任务各计各自的回执。
type ModelUsage struct {
	// Model 来自登记时的配置。旧演示的疑似敏感模型名用 DisplayName 生成编号，任务归属仍须按原始记录核对。
	Model string `json:"model"`
	// Custom 为真表示同名合计里包含自定义服务，不根据后来设置推断来源。
	Custom bool `json:"custom,omitzero"`
	// Totals 仅含该模型。
	Totals Totals `json:"totals"`
}

// TaskUsage 一次模型任务限一次尝试。未登记时不创建空回执。
type TaskUsage struct {
	// 在汇总前按原接收方和模式核对签收记录，不能只按模型名归属。
	step, approval, result, mode, recipient, originalName string
	custom                                                bool
	// Job 仅用于本机定位原任务。
	Job string `json:"job"`
	// Attempt 用于核对同一送达事实。
	Attempt string `json:"attempt"`
	// Started 是原尝试登记时间，送达不明时供用户核对。
	Started time.Time `json:"started"`
	// State 描述传输证据，不能代替业务完成状态。
	State string `json:"state"`
	// ResponseDigest 为正式回执 ID 的摘要，缺失时不得猜测或为此补发。
	ResponseDigest string `json:"responseDigest,omitzero"`
	// RequestDigest 单独标识正式请求头回执。原响应头和服务原文都不交给工作台。
	RequestDigest string `json:"requestDigest,omitzero"`
	// RequestNumber 仅接收隔离程序约定的试验编号，不能展示任意响应头。
	RequestNumber string `json:"requestNumber,omitzero"`
	// Reason 只给出本机核实的下一步原因，不含服务返回的说明。
	Reason string `json:"reason,omitzero"`
	// ModelUsage 是单任务的读数，不应与模型汇总相加。
	ModelUsage
}

// Report 按本机尝试核账。含正式与模拟两类任务时须先按模式筛选才有合计。查询不会派发、恢复或写入任何任务。
type Report struct {
	// rows 保留同一次核对的尝试，按用途重新汇总不再读盘。
	rows []attempt
	// Simulation 区分模拟与正式报表。混合账本只供内部查账，不向页面交付。
	Simulation bool `json:"simulation"`
	// All 每份尝试仅计一次，正式与模拟记录不合计。
	All Totals `json:"all"`
	// Tasks 逐个列出签收号和尝试号。
	Tasks []TaskUsage `json:"tasks"`
	// Models 按模型标识排序。
	Models []ModelUsage `json:"models"`
}

// UsageReport 在同一提交锁内重读回执，不能核对任何一份时拒绝给出不完整的总计。
func UsageReport(ctx context.Context, d *local.Data) (Report, error) {
	lock := d.CommitLock()
	lock.Lock()
	defer lock.Unlock()
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	ids, err := d.SnapshotIDs("attempts")
	if err != nil {
		return Report{}, ErrStorage
	}
	var rows []attempt
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		a, err := readAttempt(d, id)
		if err != nil {
			return Report{}, err
		}
		// 用量汇总和后续按用途归组都不需要留存暂验的回答。
		a.Response = ""
		rows = append(rows, a)
	}
	return summarize(rows), nil
}

// Belongs 先核对原接收方及其模式、用途、许可和结果键，防止过滤时漏计或张冠李戴。
func (t TaskUsage) Belongs(step, approval, result string, r Recipient) bool {
	return t.step == step && t.approval == approval && t.result == result && t.mode == r.Mode && t.originalName == r.Profile.Name && t.custom == r.Profile.Custom && t.Model == DisplayName(r.Profile.Name) && t.recipient == r.Fingerprint()
}

// ForMode 从同批尝试中仅统计指定模式，空值指旧版演示。
func (r Report) ForMode(mode string) Report {
	var rows []attempt
	for _, a := range r.rows {
		if a.Intent.Mode == mode {
			rows = append(rows, a)
		}
	}
	return filteredReport(rows, mode != "live")
}

// ForStep 从同一批已核对的尝试生成一种用途的任务与模型合计。
func (r Report) ForStep(step string) Report {
	var rows []attempt
	for _, a := range r.rows {
		if a.Intent.Step == step {
			rows = append(rows, a)
		}
	}
	return filteredReport(rows, r.Simulation)
}

func filteredReport(rows []attempt, simulation bool) Report {
	if len(rows) == 0 {
		return Report{Simulation: simulation}
	}
	return summarize(rows)
}

func summarize(rows []attempt) Report {
	live := slices.ContainsFunc(rows, func(a attempt) bool { return a.Intent.Mode == "live" })
	mixed := live && slices.ContainsFunc(rows, func(a attempt) bool { return a.Intent.Mode != "live" })
	result := Report{Simulation: !live, rows: rows}
	groups := make(map[string]ModelUsage)
	for _, a := range rows {
		name := DisplayName(a.Intent.Model)
		t := TaskUsage{custom: a.Intent.Custom, originalName: a.Intent.Model, RequestNumber: a.RequestNumber, mode: a.Intent.Mode, recipient: a.Intent.Recipient, Reason: a.Reason, step: a.Intent.Step, approval: a.Intent.Approval, result: a.Intent.Result, Job: a.Intent.Job, Attempt: a.ID, Started: a.Started, State: a.State}
		if a.Intent.Mode == "live" {
			t.ResponseDigest, t.RequestDigest = a.ResponseID, a.RequestID
		}
		t.Model = name
		t.Totals.add(a)
		result.Tasks = append(result.Tasks, t)
		// 保留证实未发的任务供用户核对，汇总只列真正计入尝试次数的模型。
		if mixed || t.Totals.Count == 0 {
			continue
		}
		group := groups[name]
		group.Model = name
		group.Custom = group.Custom || a.Intent.Custom
		group.Totals.add(a)
		groups[name] = group
		result.All.add(a)
	}
	for _, group := range groups {
		result.Models = append(result.Models, group)
	}
	slices.SortFunc(result.Models, func(a, b ModelUsage) int { return strings.Compare(a.Model, b.Model) })
	return result
}

// ForJobs 从同一批回执核对指定任务，避免将另一会话的用量混入本页。
func (r Report) ForJobs(ids map[string]bool) Report {
	var rows []attempt
	for _, a := range r.rows {
		if ids[a.Intent.Job] {
			rows = append(rows, a)
		}
	}
	return filteredReport(rows, r.Simulation)
}
