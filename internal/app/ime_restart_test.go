package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 子进程只使用父进程刚创建的临时工作区。走实际任务和文件执行者，在交接点等待父进程强停。
// 不改生产入口，不让正常退出的清理代替进程中断。
func waitForIMEKill(t *testing.T, step string) {
	t.Helper()
	base, err := os.Getwd()
	if err != nil || !strings.HasPrefix(filepath.Base(base), "ime-interrupt-") {
		t.Fatal("没有独立的测试工作区")
	}
	target := filepath.Join(base, "output")
	if err = os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	a := openExportApp(t, filepath.Join(base, "data"), target)
	one, two := saveIMESamples(t, a)
	_, initial := exportOffer(t, a, exportQuery(t, a, one, "first", ""))
	old := finishExport(t, a, initial)
	_, next := exportOffer(t, a, exportQuery(t, a, two, "checked", old.ID))
	job := queueExport(t, a, next)
	stop := func() {
		fmt.Println(old.ID, job.ID)
		_, _ = io.ReadFull(os.Stdin, make([]byte, 1))
		t.Fatal("未在交接点强停")
	}
	w, err := a.startIMEExport(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if step == "unstamped" {
		// 文件已齐但任务尚无归属记录。不能只凭相同的文件名或内容清理。
		p := w.plan
		if _, err = p.target.StageIME(w.ctx, p.space, w.id, p.output.Dictionary, p.output.Table); err != nil {
			t.Fatal(err)
		}
		stop()
	}
	if err = w.stage(); err != nil {
		t.Fatal(err)
	}
	if step == "staged" || step == "swapped" {
		stop()
	}
	intent, err := w.intent()
	if err != nil {
		t.Fatal(err)
	}
	if step == "intent" {
		stop()
	}
	if err = intent.move(w.ctx); err != nil {
		t.Fatal(err)
	}
	if step == "renamed" || step == "changed" {
		stop()
	}
	if step == "receipt" || step == "damaged" {
		if err = a.writeIMEEvidence(imeProofs, job.ID, intent.task.record); err != nil {
			t.Fatal(err)
		}
		stop()
	}
	t.Fatal("没有对应的强停位置")
}

// 只强停本次测试启动、已报告两个有效签收号并在管道上等待的子进程。
func interruptIME(t *testing.T, base, cache, step string) (string, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, exe, "-test.run=^TestIMEExportHardStop$")
	child.Dir = base
	child.Env = []string{"ZHINIAN_IME_TEST_STOP=" + step}
	for _, key := range []string{"TEMP", "TMP", "TMPDIR", "USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA"} {
		child.Env = append(child.Env, key+"="+cache)
	}
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	output, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if child.ProcessState == nil {
			_ = child.Process.Kill()
			_ = child.Wait()
		}
	}()
	scan := bufio.NewScanner(output)
	if !scan.Scan() {
		t.Fatal("未到达本次强停位置")
	}
	ids := strings.Fields(scan.Text())
	if len(ids) != 2 || !imeJobName(ids[0]) || !imeJobName(ids[1]) || ids[0] == ids[1] {
		t.Fatal("未核实两次签收")
	}
	if err = child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err = child.Wait(); !errors.As(err, &exit) || exit.Success() || ctx.Err() != nil {
		t.Fatal("未实际强停指定进程")
	}
	return ids[0], ids[1]
}

func TestIMEExportHardStop(t *testing.T) {
	if step := os.Getenv("ZHINIAN_IME_TEST_STOP"); step != "" {
		waitForIMEKill(t, step)
		return
	}
	for _, step := range []string{"staged", "intent", "renamed", "receipt", "swapped", "changed", "damaged", "unstamped"} {
		t.Run(step, func(t *testing.T) {
			base, err := os.MkdirTemp(t.TempDir(), "ime-interrupt-")
			if err != nil {
				t.Fatal(err)
			}
			cache := t.TempDir()
			t.Setenv("LOCALAPPDATA", cache)
			old, id := interruptIME(t, base, cache, step)
			target := filepath.Join(base, "output")
			data := filepath.Join(base, "data")
			stage := filepath.Join(target, "."+id+".part")
			final := filepath.Join(target, id)
			evidence := func(area string) string { return filepath.Join(data, "private", area, id, "1.json") }
			proof := evidence(imeProofs)
			hasProof := step == "receipt" || step == "damaged"
			checkEvidence := func(area string, want bool) {
				t.Helper()
				stat, err := os.Stat(evidence(area))
				if want && (err != nil || !stat.Mode().IsRegular()) || !want && !errors.Is(err, os.ErrNotExist) {
					t.Fatal("独立证据不符", area, err)
				}
			}
			published := step == "renamed" || step == "receipt" || step == "changed" || step == "damaged"
			if published {
				checkIMEFiles(t, final, 2)
			} else {
				checkIMEFiles(t, stage, 2)
			}
			checkEvidence(imeProofs, hasProof)
			checkEvidence(imeIntents, published || step == "intent")
			checkEvidence(imeHolds, false)
			checkIMEFiles(t, filepath.Join(target, old), 1)
			var altered string
			kept := filepath.Join(base, "held")
			switch step {
			case "swapped":
				if err := os.Rename(stage, kept); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(stage, 0700); err != nil {
					t.Fatal(err)
				}
				altered = filepath.Join(stage, "手工文件")
			case "changed":
				altered = filepath.Join(final, "zhinian_phrase.txt")
			case "damaged":
				altered = proof
			}
			if altered != "" {
				if err := os.WriteFile(altered, []byte("保留外改"), 0600); err != nil {
					t.Fatal(err)
				}
			}

			// 先存下故障注入后的现场。两轮启动都不能把同字节的副本当成未触碰的原件。
			preserved := []string{filepath.Join(target, old)}
			if published {
				preserved = append(preserved, final)
			} else if step != "staged" {
				preserved = append(preserved, stage)
			}
			if step == "swapped" {
				preserved = append(preserved, kept)
			}
			if hasProof {
				preserved = append(preserved, filepath.Dir(proof))
			}
			unchanged := preserveIMEFolders(t, preserved)
			var previous IMEExportJob
			for attempt := range 2 {
				a := openExportApp(t, data, target)
				p := afterIMEStartup(t, a, id)
				if len(p.Jobs) != 2 || p.Jobs[0].ID != id || p.Jobs[1].ID != old || p.Jobs[1].State != "exported" || p.Jobs[0].Grant != "" {
					t.Fatal("重启后签收或权限不符")
				}
				job := p.Jobs[0]
				if attempt > 0 && job != previous {
					t.Fatal("再次启动推进了原任务")
				}
				previous = job
				unchanged()
				checkEvidence(imeProofs, hasProof || step == "renamed")
				checkEvidence(imeIntents, published || step == "intent")
				checkEvidence(imeHolds, step == "changed" || step == "intent" || step == "unstamped" || step == "swapped")
				count := 2
				switch step {
				case "staged":
					count = 1
					if job.State != "expired" || job.Revision != 4 || job.Reason != "interrupted" || p.Latest != old || p.Blocked != "" {
						t.Fatal("未撤下已核清的原暂存")
					}
				case "renamed", "receipt":
					if job.State != "exported" || job.Revision != 5 || p.Latest != id || p.Blocked != "" {
						t.Fatal("未凭原件补回执或进度")
					}
					checkIMEFiles(t, final, 2)
				default:
					if job.State != "review" || p.Blocked != "review" || p.Latest != old {
						t.Fatal("不明结果未暂停", job.State, job.Reason, p.Blocked)
					}
					reason, revision := "uncertain", uint64(5)
					switch step {
					case "damaged":
						reason, revision = "record", 0
					case "swapped":
						revision = 4
					case "unstamped":
						revision = 3
					}
					if job.Reason != reason || job.Revision != revision {
						t.Fatal("暂停原因或核对进度错误", job.Reason, job.Revision)
					}
					if step == "intent" || step == "unstamped" {
						checkIMEFiles(t, stage, 2)
					}
					if step == "swapped" {
						checkIMEFiles(t, kept, 2)
					}
					if step == "damaged" {
						checkIMEFiles(t, final, 2)
					}
				}
				checkIMEFiles(t, filepath.Join(target, old), 1)
				if files, err := os.ReadDir(target); err != nil || len(files) != count {
					t.Fatal("目录中有重复或遗漏", err)
				}
				if altered != "" {
					if got, err := os.ReadFile(altered); err != nil || string(got) != "保留外改" {
						t.Fatal("外改或损坏现场未保留", err)
					}
				}
			}
		})
	}
}

// 从实际后台的启动路径核对持久状态。尚未完成恢复时页面也会临时显示待核对，不能只看页面文字。
func afterIMEStartup(t *testing.T, a *App, id string) IMEExports {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	defer closeApp(t, a)
	// 只有首轮恢复与任务扫描结束后才会消费唤醒。即使旧记录已经是终态，也要等这一轮完成。
	a.notifyWorker()
	result := make(chan error, 1)
	go func() { result <- a.Run(ctx) }()
	defer func() {
		a.Stop()
		if err := <-result; err != nil {
			t.Error(err)
		}
	}()
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			t.Fatal("启动核对超时")
		case <-tick.C:
			if len(a.wake) == 0 {
				panel := exportPanel(t, a)
				msgs := currentMessages(t, a)
				if panel.Blocked == "review" {
					if len(msgs.Todos) != 1 || msgs.Todos[0].ID != id || msgs.Todos[0].Kind != "ime" {
						t.Fatal("未按原签收号定位待核对任务")
					}
				} else if len(msgs.Todos) != 0 {
					t.Fatal("核实后的任务仍待核对")
				}
				return panel
			}
		}
	}
}

// 只检查测试目录和直属普通文件。用打开的句柄取身份，避免事后按同一路径查到换入件。
func preserveIMEFolders(t *testing.T, folders []string) func() {
	t.Helper()
	type entry struct {
		info os.FileInfo
		body string
	}
	inspect := func() map[string]entry {
		t.Helper()
		records := make(map[string]entry)
		save := func(name string, dir bool) {
			t.Helper()
			f, err := os.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil || info.IsDir() != dir || !dir && !info.Mode().IsRegular() {
				t.Fatal("现场项类型变化", err)
			}
			var raw []byte
			if !dir {
				raw, err = io.ReadAll(f)
				if err != nil {
					t.Fatal(err)
				}
			}
			records[name] = entry{info: info, body: string(raw)}
		}
		for _, dir := range folders {
			save(dir, true)
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range entries {
				save(filepath.Join(dir, item.Name()), false)
			}
		}
		return records
	}
	before := inspect()
	return func() {
		t.Helper()
		after := inspect()
		if len(before) != len(after) {
			t.Fatal("待保留目录中的项目数变化")
		}
		for name, old := range before {
			next, ok := after[name]
			if !ok || !os.SameFile(old.info, next.info) || !old.info.ModTime().Equal(next.info.ModTime()) || old.body != next.body {
				t.Fatal("启动核对改变了原件、修改时间或内容")
			}
		}
	}
}
