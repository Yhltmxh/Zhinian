package app

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

func exportFixture(t *testing.T) (*App, string, string) {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data, target := t.TempDir(), t.TempDir()
	a := openExportApp(t, data, target)
	t.Cleanup(func() { a.Stop(); closeApp(t, a) })
	return a, data, target
}

func exportPanel(t *testing.T, a *App) IMEExports {
	t.Helper()
	ctx := t.Context()
	panel, err := a.ListIMEExports(ctx)
	if err != nil || a.ConfirmDelivery(ctx, panel) != nil {
		t.Fatal("查询导出", err)
	}
	return panel
}

func exportQuery(t *testing.T, a *App, ref IMERef, mode, baseline string) IMEExportQuery {
	t.Helper()
	panel := exportPanel(t, a)
	return IMEExportQuery{Decision: imeDecision(t, a), Output: ref, Revision: panel.Revision, Target: panel.Target.ID, Last: panel.Latest, Mode: mode, Baseline: baseline}
}

func exportOffer(t *testing.T, a *App, query IMEExportQuery) (IMEExportPreview, IMEExportCommand) {
	t.Helper()
	ctx := t.Context()
	view, err := a.PreviewIMEExport(ctx, query)
	if err != nil || view.Query != query || a.ConfirmDelivery(ctx, view) != nil || view.Dictionary == "" || view.Table == "" || view.Ticket == "" {
		t.Fatal("无法预览导出", err)
	}
	return view, IMEExportCommand{IMEExportQuery: query, Ticket: view.Ticket, Keep: view.NeedsKeep()}
}

func queueExport(t *testing.T, a *App, cmd IMEExportCommand) IMEExportJob {
	t.Helper()
	j, err := a.SubmitIMEExport(t.Context(), cmd)
	if err != nil || j.State != "queued" || j.Revision != 1 || !grantName.MatchString(j.Grant) || j.ID != cmd.id() || j.Target != cmd.Target || j.Version != cmd.Output.Version {
		t.Fatal("导出未准确签收", j.State, err)
	}
	return j
}

func finishExport(t *testing.T, a *App, cmd IMEExportCommand) IMEExportJob {
	t.Helper()
	j := queueExport(t, a, cmd)
	if err := a.runIMEExport(t.Context()); err != nil {
		t.Fatal("执行失败", err)
	}
	panel := exportPanel(t, a)
	if len(panel.Jobs) == 0 || panel.Latest != j.ID || panel.Jobs[0].ID != j.ID || panel.Jobs[0].State != "exported" || panel.Jobs[0].Grant != "" || panel.Blocked != "" {
		t.Fatalf("发布未核实 %+v", panel.Jobs)
	}
	return panel.Jobs[0]
}

func expectEmptyIME(t *testing.T, target string) {
	t.Helper()
	list, err := os.ReadDir(target)
	if err != nil || len(list) != 0 {
		t.Fatal("非预期写入", err)
	}
}

func TestIMEExportApproval(t *testing.T) {
	a, _, target := exportFixture(t)
	one, two := saveIMESamples(t, a)
	ctx := t.Context()
	panel := exportPanel(t, a)
	if panel.Latest != "" || panel.Target.ID == "" || panel.Target.Name != filepath.Base(target) || panel.Revision != 2 || len(panel.Jobs) != 0 || panel.Blocked != "" {
		t.Fatal("初始目标不正确")
	}
	q := exportQuery(t, a, one, "first", "")
	for _, alter := range []func(*IMEExportQuery){
		func(q *IMEExportQuery) { q.Mode = "" }, func(q *IMEExportQuery) { q.Mode = "checked" },
		func(q *IMEExportQuery) { q.Baseline = "E" + strings.Repeat("e", 64) }, func(q *IMEExportQuery) { q.Last = "E" + strings.Repeat("a", 64) },
		func(q *IMEExportQuery) { q.Target = strings.Repeat("b", 64) }, func(q *IMEExportQuery) { q.Output.Read = two.Read }, func(q *IMEExportQuery) { q.Revision-- },
	} {
		bad := q
		alter(&bad)
		if v, err := a.PreviewIMEExport(ctx, bad); err == nil || v.Ticket != "" || v.Dictionary != "" {
			t.Fatal("接受失效基准或不完整选择")
		}
	}
	view, cmd := exportOffer(t, a, q)
	if view.ID != q.id() {
		t.Fatal("丢响应前无法确定用于重查的签收号")
	}
	if view.Changes != nil || view.LastVersion != 0 || view.BaselineVersion != 0 || view.Words != 2 || view.Phrases != 2 {
		t.Fatal("首次挂载应看整表")
	}
	expectEmptyIME(t, target)
	for _, alter := range []func(*IMEExportCommand){
		func(c *IMEExportCommand) { c.Mode = "unknown" }, func(c *IMEExportCommand) { c.Output = two }, func(c *IMEExportCommand) { c.RequestKey = strings.Repeat("a", 32) },
		func(c *IMEExportCommand) { c.Keep = true }, func(c *IMEExportCommand) { c.Ticket = strings.Repeat("3", 64) },
	} {
		bad := cmd
		alter(&bad)
		if _, err := a.SubmitIMEExport(ctx, bad); err == nil {
			t.Fatal("换批仍可套用原确认")
		}
	}
	_, cmd = exportOffer(t, a, q)
	j := queueExport(t, a, cmd)
	if a.ConfirmDelivery(ctx, view) == nil || a.ConfirmDelivery(ctx, panel) == nil {
		t.Fatal("已过期的预览或面板仍可交付")
	}
	if replay, err := a.SubmitIMEExport(ctx, cmd); err != nil || replay != j {
		t.Fatal("重交重复签收", err)
	}
	bad := cmd
	bad.Mode = "unknown"
	if _, err := a.SubmitIMEExport(ctx, bad); !errors.Is(err, ErrConflict) {
		t.Fatal("同键异参", err)
	}
	expectEmptyIME(t, target)
	if err := a.runIMEExport(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.runIMEExport(ctx); err != nil {
		t.Fatal(err)
	}
	current := exportPanel(t, a)
	if current.Latest != j.ID || len(current.Jobs) != 1 || current.Jobs[0].State != "exported" || current.Jobs[0].Grant != "" {
		t.Fatal("未取得唯一发布回执")
	}
	again, err := a.SubmitIMEExport(ctx, cmd)
	if err != nil || again != current.Jobs[0] {
		t.Fatal("丢响应后未查到原回执", err)
	}
	checkIMEFiles(t, filepath.Join(target, j.ID), 1)
	payload, err := json.Marshal(current)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"知年测试短语", cmd.Ticket, cmd.RequestKey, checksum([]byte(view.Table)), one.Read, filepath.Dir(target)} {
		quoted, err := json.Marshal(raw)
		if err != nil || bytes.Contains(payload, quoted[1:len(quoted)-1]) {
			t.Fatal("任务清单泄漏内容")
		}
	}
}

func TestIMEExportRollbackAndBaseline(t *testing.T) {
	a, _, root := exportFixture(t)
	one, two := saveIMESamples(t, a)
	_, first := exportOffer(t, a, exportQuery(t, a, one, "first", ""))
	j1 := finishExport(t, a, first)
	view, second := exportOffer(t, a, exportQuery(t, a, two, "checked", j1.ID))
	if view.LastVersion != 1 || view.BaselineVersion != 1 || view.Changes == nil || len(view.Changes.Changed) != 2 || len(view.Changes.Unchanged) != 2 {
		t.Fatal("未按明确选择的第一版比较")
	}
	j2 := finishExport(t, a, second)
	view, rollback := exportOffer(t, a, exportQuery(t, a, one, "unknown", ""))
	if view.LastVersion != 2 || view.BaselineVersion != 0 || view.Changes != nil || view.Words != 2 || view.Phrases != 2 {
		t.Fatal("未知基准推断了移除数或漏了整表")
	}
	j3 := finishExport(t, a, rollback)
	if j3.ID == j1.ID || len(exportPanel(t, a).Jobs) != 3 {
		t.Fatal("没有为回退另建目录")
	}
	for _, j := range []IMEExportJob{j1, j2, j3} {
		checkIMEFiles(t, filepath.Join(root, j.ID), j.Version)
	}
}

func TestIMEExportSkippedDeployment(t *testing.T) {
	a, _, root := exportFixture(t)
	one, two, three := imeSkipped(t, a)
	_, first := exportOffer(t, a, exportQuery(t, a, one, "first", ""))
	j1 := finishExport(t, a, first)
	_, second := exportOffer(t, a, exportQuery(t, a, two, "unknown", ""))
	j2 := finishExport(t, a, second)
	q := exportQuery(t, a, three, "checked", j1.ID)
	v, c := exportOffer(t, a, q)
	if q.Last != j2.ID || v.LastVersion != 2 || v.BaselineVersion != 1 || v.Changes == nil || len(v.Changes.Added) != 1 || len(v.Changes.Removed) != 1 {
		t.Fatal("把上次导出推断为部署基准")
	}
	if err := os.WriteFile(filepath.Join(root, j1.ID, "zhinian_phrase.txt"), []byte("人工"), 0600); err != nil {
		t.Fatal(err)
	}
	if a.ConfirmDelivery(t.Context(), v) == nil {
		t.Fatal("基准外改后交付了旧差异")
	}
	if _, err := a.SubmitIMEExport(t.Context(), c); err == nil {
		t.Fatal("接受外改基准")
	}
	if _, err := a.PreviewIMEExport(t.Context(), q); err == nil {
		t.Fatal("允许重新选中已外改的基准")
	}
	if names, err := os.ReadDir(root); err != nil || len(names) != 2 {
		t.Fatal("外改后写入目标")
	}
}

func TestIMEExportDetachedAndRacing(t *testing.T) {
	a, _, root := exportFixture(t)
	one, two := saveIMESamples(t, a)
	q1 := exportQuery(t, a, one, "unknown", "")
	q2 := exportQuery(t, a, two, "first", "")
	q2.RequestKey = strings.Repeat("b", 32)
	_, c1 := exportOffer(t, a, q1)
	_, c2 := exportOffer(t, a, q2)
	ctx, closeTab := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	jobs := make(chan IMEExportJob, 2)
	for _, c := range []IMEExportCommand{c1, c2} {
		wg.Go(func() {
			if j, err := a.SubmitIMEExport(ctx, c); err == nil {
				jobs <- j
			}
		})
	}
	wg.Wait()
	closeTab()
	if len(jobs) != 1 {
		t.Fatal("同一修订应只签收一批")
	}
	want := <-jobs
	done := make(chan error, 1)
	go func() { done <- a.Run(t.Context()) }()
	defer func() {
		a.Stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	until := time.Now().Add(10 * time.Second)
	for time.Now().Before(until) {
		panel, err := a.ListIMEExports(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if panel.Latest == want.ID && len(panel.Jobs) == 1 {
			checkIMEFiles(t, filepath.Join(root, want.ID), want.Version)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("关页后没有继续执行")
}

func TestIMEExportNoGuessedDirectory(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	one, _ := saveIMESamples(t, a)
	q := exportQuery(t, a, one, "unknown", "")
	if q.Target != "" {
		t.Fatal("默认配置了目标")
	}
	q.Target = strings.Repeat("8", 64)
	if _, err := a.PreviewIMEExport(t.Context(), q); err == nil {
		t.Fatal("接受页面伪造的目标")
	}
	if _, err := a.data.IMEDestination(); !errors.Is(err, local.ErrLibrary) {
		t.Fatal("错误地取得导出权")
	}
}

func TestIMEExportCancelAndRevoke(t *testing.T) {
	for _, reason := range []string{"取消", "撤导出", "撤阅读", "停止", "交接前取消", "交接前撤权", "发布后取消"} {
		t.Run(reason, func(t *testing.T) {
			a, _, root := exportFixture(t)
			one, _ := saveIMESamples(t, a)
			ctx := t.Context()
			_, cmd := exportOffer(t, a, exportQuery(t, a, one, "unknown", ""))
			j := queueExport(t, a, cmd)
			cancel := IMEExportCancel{ID: j.ID, Grant: j.Grant}
			if _, err := a.CancelIMEExport(ctx, IMEExportCancel{ID: j.ID, Grant: one.Read}); err == nil {
				t.Fatal("串用阅读许可取消导出")
			}
			switch reason {
			case "取消":
				if v, err := a.CancelIMEExport(ctx, cancel); err != nil || v.State != "cancelled" {
					t.Fatal("排队取消", err)
				}
			case "撤导出":
				revokeIME(t, a, j.Grant)
			case "撤阅读":
				revokeIME(t, a, one.Read)
			case "停止":
				a.Stop()
				if err := a.runIMEExport(ctx); err == nil {
					t.Fatal("停服后仍可执行")
				}
				expectEmptyIME(t, root)
				return
			case "交接前取消", "交接前撤权":
				work, err := a.startIMEExport(ctx, j.ID)
				if err != nil {
					t.Fatal(err)
				}
				defer work.done()
				if err = work.stage(); err != nil {
					t.Fatal(err)
				}
				if reason == "交接前取消" {
					v, err := a.CancelIMEExport(ctx, cancel)
					if err != nil || !v.Stopping {
						t.Fatal("没有记下取消", err)
					}
				} else {
					revokeIME(t, a, j.Grant)
				}
				if err = work.publish(); err == nil {
					t.Fatal("撤权或取消后仍发布")
				}
				if err = a.settleIME(ctx, j.ID, err); err != nil {
					t.Fatal(err)
				}
				job := exportPanel(t, a).Jobs[0]
				if reason == "交接前撤权" {
					if job.State != "review" {
						t.Fatal("撤权后仍核读暂存")
					}
					if _, err := os.Lstat(filepath.Join(root, j.ID)); !os.IsNotExist(err) {
						t.Fatal("撤权仍发布")
					}
					return
				}
				if job.State != "cancelled" {
					t.Fatal("取消后状态不符", job.State)
				}
				expectEmptyIME(t, root)
				return
			case "发布后取消":
				if err := a.runIMEExport(ctx); err != nil {
					t.Fatal(err)
				}
				if v, err := a.CancelIMEExport(ctx, cancel); err != nil || v.State != "exported" {
					t.Fatal("已发布被取消", err)
				}
				revokeIME(t, a, j.Grant)
				checkIMEFiles(t, filepath.Join(root, j.ID), 1)
				return
			}
			if err := a.runIMEExport(ctx); err != nil {
				t.Fatal(err)
			}
			expectEmptyIME(t, root)
			state := exportPanel(t, a).Jobs[0].State
			if state != "cancelled" && state != "expired" {
				t.Fatal("未开工的决定仍有效", state)
			}
		})
	}
}

// 整批无选用行时只提供版本预览和手动撤下提示。清空一类仍需输出完整的双文件版本。
func TestIMEExportEmptySelection(t *testing.T) {
	a, _, root := exportFixture(t)
	rows := syntheticRows()
	for i := range rows {
		rows[i].Selected = false
	}
	saveRows(t, a, IMERef{}, rows)
	first := allowVersion(t, a, 1)
	opened := openVersion(t, a, first)
	if opened.Dictionary == "" || opened.Table == "" || opened.Phrases+opened.Words != 0 {
		t.Fatal("保存版缺少空表预览")
	}
	q := exportQuery(t, a, first, "unknown", "")
	if v, err := a.PreviewIMEExport(t.Context(), q); !errors.Is(err, ErrInvalid) || v.Ticket != "" {
		t.Fatal("两表都空仍可取得发布确认")
	}
	expectEmptyIME(t, root)
	rows = opened.Rows
	rows[0].Selected = true
	saveRows(t, a, first, rows)
	second := allowVersion(t, a, 2)
	v, cmd := exportOffer(t, a, exportQuery(t, a, second, "unknown", ""))
	if v.Words+v.Phrases != 1 || v.Changes != nil {
		t.Fatal("单类导出错误")
	}
	j := finishExport(t, a, cmd)
	for name, want := range map[string]string{"zhinian.dict.yaml": v.Dictionary, "zhinian_phrase.txt": v.Table} {
		data, err := os.ReadFile(filepath.Join(root, j.ID, name))
		if err != nil || string(data) != want {
			t.Fatal("单类导出两表不完整", err)
		}
	}
}
