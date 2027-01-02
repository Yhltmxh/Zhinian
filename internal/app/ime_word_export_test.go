package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/ime"
)

const trialNote = "---\ntitle: 重庆银行接口联调\ntags:\n  - PostgreSQL\n  - 内部样本\n---\n# 正文标题\n\n这段正文和 #正文标记 不参与挑词。\n"

func trialFiles(t *testing.T, dir string) [2]string {
	t.Helper()
	var files [2]string
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatal("导出目录不只两份文件", err)
	}
	for i, name := range []string{"zhinian.dict.yaml", "zhinian_phrase.txt"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		files[i] = string(b)
		if strings.Contains(files[i], "PostgreSQL") || strings.Contains(files[i], "接口联调") || strings.Contains(files[i], "内部样本") {
			t.Fatal("待审项或出处混入成品")
		}
	}
	return files
}

func chosenTrial(t *testing.T, f noteCase, mode string) (IMECandidates, []draftRow) {
	t.Helper()
	a, ctx := f.a, t.Context()
	rows := handRows(openVersion(t, a, f.base).Rows)
	if mode == "hand" {
		return IMECandidates{}, append(rows, draftRow{Row: ime.Row{ID: strings.Repeat("b", 32), Kind: "word", Text: "重庆银行", Code: "chong qing yin hang", Selected: true}})
	}
	a.imeDemo = mode == "sample" || mode == "offline"
	selection := f.choose(t)
	q := sampleChoice(selection, f.base)
	if mode == "offline" {
		if _, err := a.SetModelSettings(ctx, modelChange()); err != nil {
			t.Fatal(err)
		}
		j := submitted(t, a, offlineDecision(t, a, selection))
		if err := a.runModels(ctx); err != nil {
			t.Fatal(err)
		}
		q.Mode, q.Task = "offline", j.ID
	} else if !a.imeDemo {
		q = localChoice(selection, f.base)
	}
	v := preparedReview(t, a, q)
	if mode == "local" {
		q.Codes = []string{"chong qing yin hang"}
		var err error
		v, err = a.IMECandidates(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
	} else {
		if _, err := a.ReviewIME(ctx, reviewCmd(v, 2, "hold", "a")); err != nil {
			t.Fatal(err)
		}
	}
	return v, append(rows, suggestedRow(t, v.Items[0], 2))
}

func TestIMEWordTrialBytes(t *testing.T) {
	var saved, old [2]string
	for _, mode := range []string{"hand", "local", "sample", "offline"} {
		t.Run(mode, func(t *testing.T) {
			a, data, root := exportFixture(t)
			f := attachDictionaryNote(t, a, data, root, t.TempDir(), trialNote)
			_, rows := chosenTrial(t, f, mode)
			cmd := acceptRows(t, a, f.base, rows)
			if h, err := a.ListIME(t.Context()); err != nil || h.Revision != 1 {
				t.Fatal("未经确认产生第二版")
			}
			commitRows(t, a, cmd)
			expectEmptyIME(t, root)
			second := allowVersion(t, a, 2)
			d, err := a.CompareIME(t.Context(), IMECompare{From: f.base, To: second, Revision: 2})
			if err != nil || len(d.Changes.Added) != 1 || len(d.Changes.Unchanged) != 1 || len(d.Changes.Removed)+len(d.Changes.Changed) > 0 || a.ConfirmDelivery(t.Context(), d) != nil {
				t.Fatal("差异不符", err)
			}
			_, publish := exportOffer(t, a, exportQuery(t, a, second, "first", ""))
			expectEmptyIME(t, root)
			job := finishExport(t, a, publish)
			folder := filepath.Join(root, job.ID)
			two := trialFiles(t, folder)
			if !strings.HasSuffix(two[0], "...\n重庆银行\tchong qing yin hang\t100\n") || !strings.HasSuffix(two[1], "\n知年评估\tznpg\t1\n") {
				t.Fatal("第二版数据行错误")
			}
			view, back := exportOffer(t, a, exportQuery(t, a, f.base, "checked", job.ID))
			if view.Changes == nil || len(view.Changes.Removed) != 1 || view.Changes.Removed[0].Text != "重庆银行" {
				t.Fatal("错误的回退差异")
			}
			rolled := finishExport(t, a, back)
			one := trialFiles(t, filepath.Join(root, rolled.ID))
			if !strings.HasSuffix(one[0], "...\n") || one[1] != two[1] || trialFiles(t, folder) != two {
				t.Fatal("回退污染原目录")
			}
			if mode == "hand" {
				saved, old = two, one
			}
			if two != saved || one != old {
				t.Fatal("与纯手填字节不一致")
			}
			if text, err := os.ReadFile(f.file); err != nil || string(text) != trialNote {
				t.Fatal("未保持原笔记")
			}
			if mode == "offline" {
				assertOneAttempt(t, a)
			}
			t.Logf("第二版两表 %d 与 %d 字节，回退后 %d 与 %d 字节", len(two[0]), len(two[1]), len(one[0]), len(one[1]))
		})
	}
}

func TestIMEWordWithdrawAndRebuild(t *testing.T) {
	for _, mode := range []string{"sample", "offline"} {
		t.Run(mode, func(t *testing.T) { checkWithdrawAndRebuild(t, mode) })
	}
}

func checkWithdrawAndRebuild(t *testing.T, mode string) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data, root, vault := t.TempDir(), t.TempDir(), t.TempDir()
	var ref, base IMERef
	var old [2]string
	var job IMEExportJob
	ctx := t.Context()
	t.Run("撤单项前后", func(t *testing.T) {
		a := reopenIME(t, data, root)
		f := attachDictionaryNote(t, a, data, root, vault, trialNote)
		base = f.base
		v, rows := chosenTrial(t, f, mode)
		copy := suggestedRow(t, v.Items[0], 3)
		copy.Code = "zhong qing yin hang"
		rows[1].Selected = false
		rows = append(rows, copy)
		commitRows(t, a, acceptRows(t, a, base, rows))
		ref = allowVersion(t, a, 2)
		out := openVersion(t, a, ref)
		if len(out.Traces) != 2 || out.Traces[0].ID != out.Traces[1].ID || out.Traces[1].Code == out.Rows[2].Code || out.Rows[1].Selected {
			t.Fatal("副本或排除原行没有继承出处")
		}
		if _, err := proposeRows(t, a, ref, handRows(out.Rows)); err == nil {
			t.Fatal("已有建议行被摘掉出处")
		}
		_, publish := exportOffer(t, a, exportQuery(t, a, ref, "first", ""))
		job = finishExport(t, a, publish)
		old = trialFiles(t, filepath.Join(root, job.ID))
		compare := IMECompare{From: base, To: ref, Revision: 2}
		diff, err := a.CompareIME(ctx, compare)
		if err != nil {
			t.Fatal(err)
		}
		preview, back := exportOffer(t, a, exportQuery(t, a, base, "checked", job.ID))
		revokeIME(t, a, v.Selection.Fields[1].Grant)
		if a.ConfirmDelivery(ctx, diff) == nil || a.ConfirmDelivery(ctx, preview) == nil || a.ConfirmDelivery(ctx, out) == nil {
			t.Fatal("撤权后交付旧响应")
		}
		if re, err := a.OpenIME(ctx, ref); err == nil || len(re.Rows) > 0 {
			t.Fatal("副本未继承全批限制")
		}
		if _, err := a.SubmitIMEExport(ctx, back); err == nil {
			t.Fatal("利用旧回退确认")
		}
		if _, err := a.CompareIME(ctx, compare); err == nil {
			t.Fatal("比较缺少来源")
		}
		if p, err := a.IMECandidates(ctx, IMECandidateQuery{IMEInput: v.IMEInput, Against: ref}); err == nil || len(p.Items) != 0 {
			t.Fatal("部分交付受限建议")
		}
		panel := exportPanel(t, a)
		if panel.Blocked != "denied" || panel.Needed != 2 || panel.Latest != job.ID || panel.Jobs[0].State != "exported" {
			t.Error("旧成品失权不应改写回执", panel.Blocked)
		}
		if _, err := a.PreviewIMEExport(ctx, exportQuery(t, a, base, "unknown", "")); err == nil {
			t.Fatal("借未知基准沿用受限成品")
		}
	})
	if t.Failed() {
		return
	}
	fresh := t.TempDir()
	a := reopenIME(t, data, fresh)
	a.imeDemo = true
	if mode == "offline" {
		assertOneAttempt(t, a)
	}
	if _, err := a.OpenIME(ctx, ref); err == nil {
		t.Fatal("重启恢复旧来源")
	}
	first := openVersion(t, a, base)
	rebuildIME(t, a, 2, base, first.Rows)
	third := allowVersion(t, a, 3)
	_, publish := exportOffer(t, a, exportQuery(t, a, third, "first", ""))
	newJob := finishExport(t, a, publish)
	clean := trialFiles(t, filepath.Join(fresh, newJob.ID))
	if !strings.HasSuffix(clean[0], "...\n") || clean[1] != old[1] || trialFiles(t, filepath.Join(root, job.ID)) != old {
		t.Fatal("重建污染旧目录或带入受限内容")
	}
	if p := exportPanel(t, a); len(p.Jobs) != 2 || p.Jobs[1].ID != job.ID {
		t.Fatal("丢失原回执")
	}
}

func TestIMEWordStagedSource(t *testing.T) {
	for _, mode := range []string{"sample", "offline"} {
		t.Run(mode, func(t *testing.T) { checkStagedSource(t, mode) })
	}
}

func checkStagedSource(t *testing.T, mode string) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	_, rows := chosenTrial(t, f, mode)
	commitRows(t, a, acceptRows(t, a, f.base, rows))
	ref := allowVersion(t, a, 2)
	_, cmd := exportOffer(t, a, exportQuery(t, a, ref, "first", ""))
	j := queueExport(t, a, cmd)
	w, err := a.startIMEExport(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer w.done()
	if err = w.stage(); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(f.file, []byte(dictionaryNote+"发布前外改"), 0600); err != nil {
		t.Fatal("未在交接结束后释放原件", err)
	}
	if err = w.publish(); err == nil {
		t.Fatal("外改后错误发布")
	}
	if _, err := os.Stat(filepath.Join(f.target, j.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("出现未授权成品")
	}
	if err = a.settleIME(ctx, j.ID, ErrConflict); err != nil {
		t.Fatal(err)
	}
	if panel := exportPanel(t, a); len(panel.Jobs) != 1 || panel.Jobs[0].State != "review" {
		t.Fatal("原件失效后未保留现场核对")
	}
}

func TestIMEWordRestartSingleWithdrawal(t *testing.T) {
	for _, mode := range []string{"sample", "offline"} {
		t.Run(mode, func(t *testing.T) { checkRestartSingleWithdrawal(t, mode) })
	}
}

func checkRestartSingleWithdrawal(t *testing.T, mode string) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data, root, vault := t.TempDir(), t.TempDir(), t.TempDir()
	var second IMERef
	var tag string
	t.Run("保存", func(t *testing.T) {
		a := reopenIME(t, data, root)
		f := attachDictionaryNote(t, a, data, root, vault, trialNote)
		v, rows := chosenTrial(t, f, mode)
		tag = v.Selection.Fields[1].Grant
		commitRows(t, a, acceptRows(t, a, f.base, rows))
		second = allowVersion(t, a, 2)
	})
	for _, withdrawn := range []bool{false, true} {
		if t.Failed() {
			return
		}
		t.Run("同一主库重启", func(t *testing.T) {
			a := reopenIME(t, data, root)
			if _, err := a.data.OpenVault(vault); err != nil {
				t.Fatal(err)
			}
			a.imeDemo = true
			if mode == "offline" {
				assertOneAttempt(t, a)
			}
			if !withdrawn {
				if v := openVersion(t, a, second); len(v.Traces) != 1 {
					t.Fatal("重启丢失原出处")
				}
				revokeIME(t, a, tag)
				return
			}
			if v, err := a.OpenIME(t.Context(), second); err == nil || len(v.Rows)+len(v.Traces) > 0 {
				t.Fatal("重启后恢复已经失权的模拟建议")
			}
		})
	}
}

func assertOneAttempt(t *testing.T, a *App) {
	t.Helper()
	v := jobsPanel(t, a)
	if len(v.Jobs) != 1 || len(v.Usage.Tasks) != 1 || v.Usage.All.Count != 1 || v.Usage.All.Total.Known != "150" || v.Usage.All.Uncertain != 0 {
		t.Fatal("离线请求未按原任务只计算一次")
	}
}
