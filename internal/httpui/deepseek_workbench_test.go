package httpui

import (
	"bufio"
	"context"
	"crypto/sha256"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/model"
)

// 只有 Go 测试二进制提供这项参数。不能指定接收地址、凭据、请求内容或文件位置。
var workbenchCase = flag.String("offline-sample", "", "隔离工作台合成样本")

// 默认自动从 Go 签收并核实。浏览器另从独立进程交接，真正结束进程后才允许重开。
func TestDeepSeekWorkbench(t *testing.T) {
	sample, service := strings.CutPrefix(*workbenchCase, "service-")
	sample, custom := strings.CutPrefix(sample, "custom-")
	edge := sample == "daily-lost" || sample == "daily-cancel"
	if edge && service && !custom {
		sample = strings.TrimPrefix(sample, "daily-")
	}
	if custom && (!service || (sample != "first" && sample != "second" && sample != "intent" && sample != "visibility")) {
		t.Fatal("未知自定义服务样本")
	}
	if service && sample != "localbook" && sample != "maintenance" && sample != "daily" && sample != "resume" && sample != "first" && sample != "second" && sample != "intent" && sample != "visibility" && sample != "decline" && sample != "cancel" && sample != "lost" {
		t.Fatal("不支持的正式路径合成样本")
	}
	root := t.TempDir()
	var output, vault string
	if sample != "" {
		dir, err := os.Getwd()
		if err != nil || !strings.HasPrefix(filepath.Base(dir), "zhinian-3b-") || os.Getenv("LOCALAPPDATA") != filepath.Join(dir, "profile") {
			t.Fatal("须从隔离试用目录启动")
		}
		root = dir
		switch sample {
		case "words", "empty", "decline", "visibility", "candidate", "first-candidate":
			vault = filepath.Join(root, "vault")
			output = filepath.Join(root, "output")
		case "intent", "other", "clarify", "manual":
			output = filepath.Join(root, "output")
		case "localbook", "maintenance", "daily", "resume", "first", "second", "close", "start-go", "continue", "cancel", "lost", "check-go", "finish-go":
		default:
			t.Fatal("未知试用样本")
		}
	} else {
		sample = "start-go"
		t.Setenv("LOCALAPPDATA", t.TempDir())
	}
	d, err := local.OpenWorkspaceWithIME(filepath.Join(root, "data"), vault, "", "", output)
	if err != nil {
		t.Fatal("未能打开隔离目录")
	}
	t.Cleanup(func() {
		if d.Close() != nil {
			t.Error("隔离目录关闭失败")
		}
	})
	name := sample
	if name == "finish-go" {
		name = "continue"
	}
	if custom {
		name = "custom-" + name
	}
	if service {
		name = "service-" + name
	}
	a, receiver := newReceiver(t, d, name)
	receiver.stream = service && !custom && (edge || sample == "maintenance" || sample == "daily" || sample == "resume")
	if sample == "daily" {
		receiver.release = make(chan struct{}, 1)
	}
	startOfflineWorker(t, &Server{App: a})
	switch sample {
	case "start-go":
		c := previewFromGo(t, a)
		receiver.check(t, 0)
		if _, err = a.SubmitChat(t.Context(), c); err != nil {
			t.Fatal(err)
		}
		waitConversation(t, a, c.Session, 1)
		checkGoChat(t, a, "start-go")
		receiver.check(t, 1)
		if *workbenchCase == "" {
			return
		}
	case "continue", "finish-go", "second", "check-go":
		previous := "start-go"
		if sample == "second" {
			previous = "first"
		}
		if sample == "check-go" {
			previous = "continue"
		}
		v := checkGoChat(t, a, previous)
		receiver.check(t, 0)
		if sample == "finish-go" {
			finishFromGo(t, a, v)
			receiver.check(t, 1)
		}
	}
	runWorkbench(t, a, receiver, d, sample)
}

func workbenchMode() string {
	if strings.HasPrefix(*workbenchCase, "service-") {
		return "live"
	}
	return "isolated"
}

// 由 Go 重读原轮次和三项 Token，用原任务追溯回答，不能从接收端或浏览器缓存补出记录。
func checkGoChat(t *testing.T, a *app.App, sample string) app.ChatView {
	t.Helper()
	ctx := t.Context()
	list, err := a.ListChats(ctx)
	if err != nil || a.ConfirmDelivery(ctx, list) != nil || len(list.Sessions) != 1 || list.Mode != workbenchMode() {
		t.Fatal("原会话不可重开")
	}
	names := []string{sample}
	if sample == "second" {
		names = []string{"first", "second"}
	}
	if sample == "continue" || sample == "finish-go" {
		names = []string{"start-go", "continue"}
	}
	v, err := a.ChatTurns(ctx, list.Sessions[0].ID)
	if err != nil || a.ConfirmDelivery(ctx, v) != nil || v.Usage.Simulation != (workbenchMode() == "isolated") || len(v.Turns) != len(names) || len(v.Usage.Tasks) != len(names) {
		t.Fatal("会话轮次不符")
	}
	for i, row := range v.Turns {
		expected := sampleResponse(names[i])
		if strings.HasPrefix(*workbenchCase, "service-custom-") && (!row.Task.Custom || !row.Recipient.Profile.Custom || row.Recipient.Profile.Provider != "合成平台" || row.Recipient.Profile.Name != "sample/chat:1" || row.Recipient.Profile.Endpoint != "https://api.synth.test:8443/v1/chat/completions" || len(v.Usage.Models) != 1 || !v.Usage.Models[0].Custom) {
			t.Fatal("历史接收方或模型用量随现行设置改变")
		}
		if row.Question != expected.turns[len(expected.turns)-1] || row.Answer != expected.answer || row.Task.ID != row.Job || row.Task.State != "completed" || len(row.History) != i || i == 1 && row.History[0] != v.Turns[0].Job {
			t.Fatal("未重读完整的原始一轮")
		}
		index := slices.IndexFunc(v.Usage.Tasks, func(u model.TaskUsage) bool { return u.Job == row.Job })
		if index < 0 {
			t.Fatal("原尝试丢失")
		}
		checkUsage(t, v.Usage.Tasks[index], expected)
	}
	return v
}

func checkUsage(t *testing.T, u model.TaskUsage, s localAnswer) {
	t.Helper()
	v := u.Totals
	number := strconv.Itoa(s.number)
	if workbenchMode() == "live" {
		digest := func(id string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(id))) }
		if u.RequestNumber != "" || u.ResponseDigest != digest("trial-"+number) || u.RequestDigest != digest("trial-request-"+number) {
			t.Fatal("原回执的正式摘要不符")
		}
	} else if u.RequestNumber != "trial-request-"+number || u.RequestDigest != "" || u.ResponseDigest != "" {
		t.Fatal("试用编号与正式回执混淆")
	}
	if u.State != "received" || v.Count != 1 || v.Uncertain != 0 || v.Input.Known != strconv.Itoa(s.input) || v.Output.Known != strconv.Itoa(s.output) || v.Total.Known != strconv.Itoa(s.input+s.output) || v.Input.Missing+v.Output.Missing+v.Total.Missing != 0 {
		t.Fatal("原请求与三项用量不符")
	}
}

func finishFromGo(t *testing.T, a *app.App, v app.ChatView) {
	t.Helper()
	ctx := t.Context()
	access, err := a.ModelAccess(ctx)
	if err != nil || access.Keys.Revision != 1 || access.Keys.Global.State != "missing" || access.Keys.Global.Version == "" {
		t.Fatal("重启后应只有上次的凭据版本")
	}
	if _, err = a.ChangeModelKey(ctx, app.KeyChange{Revision: 1, Slot: "global", Action: "memory", Expected: access.Keys.Global.Version}); err != nil {
		t.Fatal(err)
	}
	in, err := a.AllowChatInput(ctx, app.ChatRead{Decision: testDecision(t, a, "7"), Session: v.Session.ID})
	if err != nil {
		t.Fatal(err)
	}
	q := app.ChatQuery{Session: v.Session.ID, Step: "chat.ask", Revision: v.Revision, Intake: in.ID}
	q.Question, q.History = goNext, []string{v.Turns[0].Job}
	preview, err := a.PreviewChat(ctx, q)
	if err != nil || a.ConfirmDelivery(ctx, preview) != nil || len(preview.Messages) != 4 || preview.Messages[2].Content != goReply {
		t.Fatal("Go 未核对原回答")
	}
	cmd := app.ChatSubmission{ChatQuery: q, Decision: testDecision(t, a, "8"), Ticket: preview.Ticket, Scope: preview.Scope, Dispatch: true, Stage: true}
	if _, err = a.SubmitChat(ctx, cmd); err != nil {
		t.Fatal(err)
	}
	waitConversation(t, a, q.Session, 2)
	checkGoChat(t, a, "continue")
}

// 控制管道只供测试进程使用，不接受自定义请求或密钥。
// 终端显示和正式启动器相同的临时配对信息，不把地址和配对码写入测试日志。
func runWorkbench(t *testing.T, a *app.App, receiver *receiver, d *local.Data, sample string) {
	t.Helper()
	socket, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal("回环监听失败")
	}
	address := socket.Addr().String()
	s := New(address, func(pin string) error { _, e := fmt.Println("配对码", pin); return e })
	s.App = a
	server := http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second}
	stopped := make(chan error, 1)
	go func() { stopped <- server.Serve(socket) }()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if server.Shutdown(ctx) != nil || <-stopped != http.ErrServerClosed {
			t.Error("本机工作台未正常退出")
		}
	}()
	fmt.Printf("知年 http://%s/\n", address)
	if s.PairingCode() != nil {
		t.Fatal("本机配对不可用")
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		switch scanner.Text() {
		case "linux-fixture":
			// 先在无 DPAPI 的主机核实真实保护失败且没有降级，再由 Go 独立装配回环样本。
			// Windows 必须走工作台的保存与重启路径，不能使用这个夹具。
			v, err := a.ModelAccess(t.Context())
			slot, key := "global", v.Keys.Global
			if receiver.custom && (sample == "intent" || sample == "visibility") {
				slot, key = "dictionary", v.Keys.Dictionary
			}
			if runtime.GOOS != "linux" || err != nil || v.Mode != "live" || key.State != "missing" || key.Version == "" {
				t.Fatal("无法核对当前用户保护失败后的状态")
			}
			_, err = a.ChangeModelKey(t.Context(), app.KeyChange{Live: true, Revision: v.Keys.Revision, Expected: key.Version, Slot: slot, Action: "memory"})
			if err != nil {
				t.Fatal("不能装配本机测试凭据")
			}
			fmt.Println("已装配合成样本")
		case "counts":
			fmt.Println("计数", receiver.wire.Handoffs(), receiver.arrived.Load(), receiver.valid.Load())
		case "release":
			select {
			case receiver.release <- struct{}{}:
			default:
				t.Fatal("接收端不在等待")
			}
		case "check":
			checkWorkbench(t, a, d, sample)
			fmt.Println("核对完成")
		case "stop":
			return
		default:
			t.Fatal("无效控制命令")
		}
	}
}

func checkWorkbench(t *testing.T, a *app.App, d *local.Data, sample string) {
	t.Helper()
	switch sample {
	case "localbook":
		h, e := a.ListIME(t.Context())
		if e != nil || h.Revision != 2 {
			t.Fatal("无模型试用的版本数不符")
		}
		opened, e := a.OpenIME(t.Context(), h.Versions[0].IMERef)
		if e != nil || len(opened.Rows) != 1 || opened.Rows[0].Text != "知年" || opened.Rows[0].Selected || a.ConfirmDelivery(t.Context(), opened) != nil {
			t.Fatal("接手续办或排除失败")
		}
	case "maintenance":
		ctx := t.Context()
		h, e := a.ListIME(ctx)
		if e != nil || h.Revision != 2 {
			t.Fatal("只应保存首版与改口后的第二版")
		}
		opened, e := a.OpenIME(ctx, h.Versions[0].IMERef)
		if e != nil || len(opened.Rows) != 1 || opened.Rows[0].Code != "grt" || opened.Rows[0].Text != "goroutine" || !opened.Rows[0].Selected || a.ConfirmDelivery(ctx, opened) != nil {
			t.Fatal("词典保存内容不符")
		}
		list, e := a.ListChats(ctx)
		if e != nil || len(list.Sessions) != 1 {
			t.Fatal("查改词典另建了会话")
		}
		turns, e := a.ChatTurns(ctx, list.Sessions[0].ID)
		if e != nil || len(turns.Turns) != 7 || a.ConfirmDelivery(ctx, turns) != nil {
			t.Fatal("连续对话缺少原始轮次")
		}
		for i, want := range []string{"dictionary_update", "dictionary_query", "dictionary_update", "dictionary_update", "想查哪个**词条**？"} {
			turn := turns.Turns[i+1]
			if !turn.Tools || turn.Hint == nil || turn.Hint.Value != want || turn.Answer != "" || len(turn.History) != 0 {
				t.Fatal("第", i+2, "轮原生工具回执或上文不符")
			}
		}
		first, last := turns.Turns[0], turns.Turns[6]
		if first.Tools || last.Tools || len(last.History) != 1 || last.History[0] != first.Job || last.Answer == "" {
			t.Fatal("词典轮次进入普通问答上文")
		}
	case "daily", "resume":
		meta, err := a.ListChats(t.Context())
		if err != nil || len(meta.Sessions) != 2 || meta.Sessions[0].Title != "" || meta.Sessions[1].Title != "" || a.ConfirmDelivery(t.Context(), meta) != nil {
			t.Fatal("通用会话列表不能包含首问")
		}
		sessions, err := a.ChatHistory(t.Context())
		if err != nil || len(sessions.Sessions) != 2 || a.ConfirmDelivery(t.Context(), sessions) != nil {
			t.Fatal("普通对话会话数错误")
		}
		for _, s := range sessions.Sessions {
			v, err := a.ChatTurns(t.Context(), s.ID)
			if err != nil || a.ConfirmDelivery(t.Context(), v) != nil {
				t.Fatal("普通对话读取失败")
			}
			indices := []int{0, 1, 2}
			history := []int{0, 1, 0}
			if s.Title == "新话题，问候一下" {
				indices, history = []int{3}, []int{0}
			} else if s.Title != walk {
				t.Fatal("非首问标题")
			} else if sample == "resume" {
				indices = append(indices, 4)
				history = append(history, 3)
			}
			if len(v.Turns) != len(indices) || len(v.Usage.Tasks) != len(indices) {
				t.Fatal("轮次与用量总数错误")
			}
			for i, idx := range indices {
				row := v.Turns[i]
				scope := dailyAnswers()[idx]
				if row.Answer != scope.answer || row.Question != scope.turns[len(scope.turns)-1] || len(row.History) != history[i] {
					t.Fatal("普通问答上文或回复错误")
				}
				pos := slices.IndexFunc(v.Usage.Tasks, func(u model.TaskUsage) bool { return u.Job == row.Job })
				if pos < 0 {
					t.Fatal("没有尝试记录")
				}
				checkUsage(t, v.Usage.Tasks[pos], scope)
			}
		}
	case "first", "second", "start-go", "continue", "close", "lost", "finish-go", "check-go":
		if sample == "check-go" {
			sample = "continue"
		}
		checkGoChat(t, a, sample)
	case "intent", "other", "clarify", "words", "manual":
		verifyWorkbenchVersion(t, a, sample)
	case "cancel":
		v, err := a.ListChatJobs(t.Context())
		if err != nil || v.Gap || len(v.Jobs) != 1 || v.Jobs[0].Task.State != "unknown" || !v.Jobs[0].Task.Cancelled || v.Overall.Count != 1 || v.Overall.Uncertain != 1 || v.Overall.Total.Missing != 1 {
			t.Fatal("停止后没有保留原尝试与未知用量")
		}
	case "candidate", "first-candidate":
		list, e := a.ListChats(t.Context())
		if e != nil || len(list.Sessions) != 1 {
			t.Fatal("未找到候选改码会话")
		}
		turns, e := a.ChatTurns(t.Context(), list.Sessions[0].ID)
		if e != nil || len(turns.Turns) != 1 || len(turns.Usage.Tasks) != 1 || a.ConfirmDelivery(t.Context(), turns) != nil {
			t.Fatal("无法按会话核对候选改码")
		}
		row := turns.Turns[0]
		if row.Question != codeRequest || row.Hint == nil || row.Hint.Action != "code" || row.Hint.Value != "pgdb" || row.Task.State != "completed" {
			t.Fatal("改码建议与原句不符")
		}
		checkUsage(t, turns.Usage.Tasks[0], sampleResponse(sample))
		versions, e := a.ListIME(t.Context())
		var version uint64
		if sample == "candidate" {
			version = 1
		}
		if e != nil || versions.Revision != version {
			t.Fatal("核对候选时写入了词典")
		}
	case "empty", "decline", "visibility":
		v, err := a.ListModelJobs(t.Context())
		if err != nil || v.Gap || len(v.Jobs) != 1 || len(v.Usage.Tasks) != 1 {
			t.Fatal("不能核实唯一请求")
		}
		if workbenchMode() == "live" {
			if !v.Live || v.Simulation || v.Usage.Simulation {
				t.Fatal("正式建议混入了模拟统计")
			}
			if sample == "visibility" {
				list, e := a.ListIME(t.Context())
				if e != nil || list.Revision != 0 {
					t.Fatal("未确认就改动了词表")
				}
				batch, e := a.ModelCandidates(t.Context(), app.ModelReview{Job: v.Jobs[0].ID})
				if e != nil || batch.Mode != "live" || !batch.Saved || batch.Read == "" || len(batch.Items) != 2 || batch.Items[0].Source != "重庆银行接口联调" || batch.Items[1].Source != "PostgreSQL" || a.ConfirmDelivery(t.Context(), batch) != nil {
					t.Fatal("按原任务重读建议或出处失败")
				}
			}
		}
		if sample == "empty" || sample == "visibility" {
			checkUsage(t, v.Usage.Tasks[0], sampleResponse(sample))
		} else if v.Jobs[0].State != "invalid" || v.Usage.Tasks[0].Reason != "declined" || v.Usage.All.Total.Known != "220" {
			t.Fatal("未拒存或丢失用量")
		}
	}
	want := 0
	if sample == "words" || sample == "empty" || sample == "visibility" || sample == "candidate" || sample == "first-candidate" {
		want = 1
	}
	if ids, e := d.SnapshotIDs("results"); e != nil || len(ids) != want {
		t.Fatal("正式词条结果数量不符")
	}
}

// 用另一个业务入口确认两页操作落在同一份词典上。正式版与对照版都按用户给出的读权重开。
func verifyWorkbenchVersion(t *testing.T, a *app.App, sample string) {
	t.Helper()
	ctx := t.Context()
	list, e := a.ListIME(ctx)
	if e != nil || len(list.Versions) != 2 || list.Revision != 2 || a.ConfirmDelivery(ctx, list) != nil {
		t.Fatal("已确认版本数不符")
	}
	open := func(i int) app.IMEOpened {
		v, e := a.OpenIME(ctx, list.Versions[i].IMERef)
		if e != nil || v.Version != uint64(2-i) || a.ConfirmDelivery(ctx, v) != nil {
			t.Fatal("用户没有允许读取此版本")
		}
		return v
	}
	one, two := open(1), open(0)
	if len(one.Rows) != 1 || one.Rows[0].Kind != "phrase" || one.Rows[0].Text != "知年评估" || one.Rows[0].Code != "znpg" || !one.Rows[0].Selected {
		t.Fatal("第一版不是合成基准")
	}
	if sample == "intent" || sample == "other" || sample == "clarify" {
		one.Rows[0].Code = "pgdb"
		if !slices.Equal(one.Rows, two.Rows) || len(two.Traces) != 0 {
			t.Fatal("修改了短码之外的内容")
		}
		v, e := a.ListChats(ctx)
		if e != nil || len(v.Sessions) != 1 || a.ConfirmDelivery(ctx, v) != nil {
			t.Fatal("意图的原会话丢失")
		}
		turn := waitConversation(t, a, v.Sessions[0].ID, 1)
		h := turn.Turns[0].Hint
		action, value := "code", "pgdb"
		if sample == "clarify" {
			action, value = "clarify", ""
		}
		if h == nil || h.Action != action || h.Value != value || turn.Turns[0].Answer != "" {
			t.Fatal("本机改码不能改变原意图回执或冒充问答")
		}
		checkUsage(t, turn.Usage.Tasks[0], sampleResponse(sample))
		return
	}
	if len(two.Rows) != 3 || two.Rows[0] != one.Rows[0] || two.Rows[1].Text != "重庆银行" || two.Rows[1].Code != "chong qing yin hang" || two.Rows[2].Text != "PostgreSQL" || two.Rows[2].Code != "pgsql" {
		t.Fatal("建议纠音改码后的内容不正确")
	}
	jobs, err := a.ListModelJobs(ctx)
	if err != nil || jobs.Gap {
		t.Fatal("无法核实词条任务")
	}
	if sample == "manual" {
		if len(two.Traces) != 0 || len(jobs.Jobs) != 0 {
			t.Fatal("手填对照混入模型结果")
		}
		return
	}
	if len(jobs.Jobs) != 1 || len(jobs.Usage.Tasks) != 1 || len(two.Traces) != 2 {
		t.Fatal("词条出处或尝试数量不符")
	}
	checkUsage(t, jobs.Usage.Tasks[0], sampleResponse(sample))
	view, e := a.ModelCandidates(ctx, app.ModelReview{Job: jobs.Jobs[0].ID, Against: two.IMERef})
	if e != nil || !view.Saved || view.Read == "" || len(view.Items) != 2 || a.ConfirmDelivery(ctx, view) != nil {
		t.Fatal("无法按原任务重读已存的建议")
	}
	for i, item := range view.Items {
		if item.Version != 2 || item.State != "adopted" || item.Original != []string{"zhong qing yin xing", "znpg"}[i] || item.Source != []string{"重庆银行接口联调", "PostgreSQL"}[i] {
			t.Fatal("人工修改丢失了原建议或来源")
		}
	}
}
