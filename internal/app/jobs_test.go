package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

const demoKey = "d0d3f3553c264616aaaf7b20d878e8d0"
const secondKey = "b1d22fc22f0440a8a6804196e9dd69f0"

func openApp(t *testing.T, dir string) *App {
	t.Helper()
	data, err := local.OpenData(dir)
	if err != nil {
		t.Fatal(err)
	}
	return New(data)
}

func closeApp(t *testing.T, a *App) {
	t.Helper()
	if err := a.data.Close(); err != nil {
		t.Fatal(err)
	}
}

func submitDemo(t *testing.T, a *App, key string, slow bool) Job {
	t.Helper()
	j, err := a.Submit(t.Context(), DemoCommand{RequestKey: key, Slow: slow})
	if err != nil || j.ID == "" || j.Revision != 1 || j.State != "queued" || j.Kind != "demo" || j.Created.IsZero() || j.Updated.IsZero() || len(j.Items) != 3 {
		t.Fatal("未持久签收演示任务", err)
	}
	for _, item := range j.Items {
		if item.Outcome != "pending" || item.Reason != "" {
			t.Fatal("签收时已有结果")
		}
	}
	return j
}

func TestDurableSubmission(t *testing.T) {
	dir := t.TempDir()
	a := openApp(t, dir)
	j := submitDemo(t, a, demoKey, true)
	before, err := a.data.ReadSnapshot("tasks", j.ID)
	if err != nil {
		t.Fatal(err)
	}
	// 从实际落盘的数据验证有签收信息和可续办输入，不能依赖界面或再读一份新的演示样本。
	var stored struct {
		RequestKey string         `json:"requestKey"`
		Hash       string         `json:"hash"`
		Input      jsontext.Value `json:"input"`
	}
	if err := json.Unmarshal(before.Body, &stored); err != nil || stored.RequestKey != demoKey || len(stored.Hash) != 64 {
		t.Fatal("缺失签收键或命令摘要", err)
	}
	preview, err := InspectDemo(stored.Input)
	if err != nil || len(preview.Ready) != 1 || preview.Invalid != 1 || preview.Duplicates != 1 {
		t.Fatal("输入不足以续办", err)
	}
	if bytes.Contains(stored.Input, []byte("http://")) {
		t.Fatal("混入了实例联络信息")
	}
	closeApp(t, a)
	a = openApp(t, dir)
	defer closeApp(t, a)
	again := submitDemo(t, a, demoKey, true)
	if !reflect.DeepEqual(again, j) {
		t.Fatal("响应丢失后重交创建了新任务")
	}
	if bad, err := a.Submit(t.Context(), DemoCommand{RequestKey: demoKey}); !errors.Is(err, ErrConflict) || bad.ID != "" {
		t.Fatal("异参重交未冲突")
	}
	after, err := a.data.ReadSnapshot("tasks", j.ID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("重交修改了记录", err)
	}
	again.Items[0].Outcome = "done"
	got, err := a.GetJob(j.ID)
	if err != nil || !reflect.DeepEqual(got, j) {
		t.Fatal("调用方改变了任务")
	}
	list, err := a.Jobs()
	if err != nil || list.Isolated != 0 || !reflect.DeepEqual(list.Jobs, []Job{j}) {
		t.Fatal("重启后未找到签收", err)
	}
	safe, err := json.Marshal(list)
	if err != nil || bytes.Contains(safe, []byte(demoKey)) || bytes.Contains(safe, []byte("预算还没定")) || bytes.Contains(safe, []byte(stored.Hash)) {
		t.Fatal("任务列表泄露了签收数据")
	}
}

func TestSubmissionRejected(t *testing.T) {
	dir := t.TempDir()
	a := openApp(t, dir)
	defer closeApp(t, a)
	for _, key := range []string{"", "../test", strings.Repeat("a", 33), "not-a-fixed-key"} {
		if j, err := a.Submit(t.Context(), DemoCommand{RequestKey: key}); !errors.Is(err, ErrInvalid) || j.ID != "" {
			t.Fatal("接受了坏键")
		}
	}
	if j, err := a.GetJob("../private"); !errors.Is(err, ErrNotFound) || j.ID != "" {
		t.Fatal("根据无效 ID 打开了私有文件")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if j, err := a.Submit(ctx, DemoCommand{RequestKey: demoKey}); !errors.Is(err, context.Canceled) || j.ID != "" {
		t.Fatal("请求早已断开仍然签收")
	}
	list, err := a.Jobs()
	if err != nil || len(list.Jobs) != 0 || list.Isolated != 0 {
		t.Fatal("失败请求遗留任务")
	}
	// 以常规文件阻塞创建任务目录，确认保存被拒绝时绝不发放任务 ID。
	if err := os.WriteFile(filepath.Join(dir, "private", "tasks"), []byte("阻止写入"), 0600); err != nil {
		t.Fatal(err)
	}
	if j, err := a.Submit(t.Context(), DemoCommand{RequestKey: demoKey}); err == nil || j.ID != "" {
		t.Fatal("未保存就签收")
	}
}

func TestRacingSubmission(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			j, err := a.Submit(t.Context(), DemoCommand{RequestKey: demoKey})
			if err != nil || j.Revision != 1 {
				t.Error("同键并发未复用", err)
			}
		})
	}
	wg.Wait()
	list, err := a.Jobs()
	if err != nil || len(list.Jobs) != 1 || list.Isolated != 0 {
		t.Fatal("并发重复接单", err)
	}
}

func TestOneBrokenJobStaysIsolated(t *testing.T) {
	dir := t.TempDir()
	a := openApp(t, dir)
	j := submitDemo(t, a, demoKey, false)
	healthy := submitDemo(t, a, secondKey, false)
	closeApp(t, a)
	path := filepath.Join(dir, "private", "tasks", j.ID, "1.json")
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	a = openApp(t, dir)
	defer closeApp(t, a)
	list, err := a.Jobs()
	if err != nil || list.Isolated != 1 || !reflect.DeepEqual(list.Jobs, []Job{healthy}) {
		t.Fatal("损坏任务没有单独隔离", err)
	}
	if _, err := a.GetJob(j.ID); !errors.Is(err, ErrIsolated) {
		t.Fatal("损坏任务被当成正常或不存在")
	}
	if j, err := a.Submit(t.Context(), DemoCommand{RequestKey: demoKey}); !errors.Is(err, ErrIsolated) || j.ID != "" {
		t.Fatal("同键重交覆盖了损坏证据")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "{" {
		t.Fatal("损坏的原件已被改动")
	}
}

// 子进程 ready 时仅持有目录，尚未调用 Submit。收到任务 ID 时已完成签收。
// 两个时点都直接结束进程，避免 Close 或正常退出掩盖尚未落盘的问题。
func TestKillAtReceipt(t *testing.T) {
	if path := os.Getenv("ZHINIAN_TEST_RECEIPT"); path != "" {
		a := openApp(t, path)
		defer closeApp(t, a)
		fmt.Println("ready")
		if _, err := io.ReadFull(os.Stdin, make([]byte, 1)); err != nil {
			t.Fatal(err)
		}
		receipt := submitDemo(t, a, demoKey, true)
		fmt.Println(receipt.ID)
		if _, err := io.ReadFull(os.Stdin, make([]byte, 1)); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, after := range []bool{false, true} {
		t.Run(map[bool]string{true: "签收后", false: "签收前"}[after], func(t *testing.T) {
			dir := t.TempDir()
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, exe, "-test.run=^TestKillAtReceipt$")
			cmd.Env = []string{"ZHINIAN_TEST_RECEIPT=" + dir}
			input, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			output, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				// 仅测试中途失败时尽力回收。正常流程在下方检查强停及退出结果。
				if cmd.ProcessState == nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
			})
			lines := bufio.NewScanner(output)
			if !lines.Scan() || lines.Text() != "ready" {
				t.Fatal("子进程未就绪")
			}
			var id string
			if after {
				if _, err := input.Write([]byte{1}); err != nil {
					t.Fatal(err)
				}
				if !lines.Scan() || !strings.HasPrefix(lines.Text(), "J") {
					t.Fatal("子进程没有签收")
				}
				id = lines.Text()
			}
			if err := cmd.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Wait(); err == nil {
				t.Fatal("进程未被强停")
			}
			a := openApp(t, dir)
			defer closeApp(t, a)
			list, err := a.Jobs()
			if err != nil || list.Isolated != 0 {
				t.Fatal("重启不能盘点", err)
			}
			if !after {
				if len(list.Jobs) != 0 {
					t.Fatal("未接单就排队")
				}
				return
			}
			if len(list.Jobs) != 1 || list.Jobs[0].ID != id || submitDemo(t, a, demoKey, true).ID != id {
				t.Fatal("强停后任务丢失或重复")
			}
		})
	}
}

func TestInconsistentCommandIsIsolated(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	j := submitDemo(t, a, demoKey, true)
	// 文件封装完好、命令摘要和输入不符时，仍不能使用任务。
	s, err := a.data.ReadSnapshot("tasks", j.ID)
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.Replace(s.Body, []byte(`"slow":true`), []byte(`"slow":false`), 1)
	if bytes.Equal(changed, s.Body) {
		t.Fatal("反例未命中")
	}
	if _, err := a.data.SaveSnapshot("tasks", j.ID, 1, changed); err != nil {
		t.Fatal(err)
	}
	if _, err := a.GetJob(j.ID); !errors.Is(err, ErrIsolated) {
		t.Fatal("只检查文件未复核命令")
	}
}

func TestListFailureHidesPath(t *testing.T) {
	dir := t.TempDir()
	a := openApp(t, dir)
	closeApp(t, a)
	list, err := a.Jobs()
	if !errors.Is(err, ErrStorage) || len(list.Jobs) != 0 {
		t.Fatal("不可读时误报空清单")
	}
	var pathErr *os.PathError
	if errors.As(err, &pathErr) || strings.Contains(err.Error(), dir) {
		t.Fatal("任务列表返回内部文件错误")
	}
}
