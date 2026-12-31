package app

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

const trialWordStep = "dictionary.suggest"

func stopSample(step string) (string, string) {
	switch step {
	case policy.Ask:
		return "本机中断问题", "RAW_TRIAL_跨进程原答"
	case policy.Understand:
		return "请查找 RAW_TRIAL", `{"action":"find","value":"RAW_TRIAL"}`
	default:
		return "", trialObject
	}
}

// 在真实的两代快照发布点直接结束子进程。既不调用 Stop、Close，也不手工拼造任务状态。
func stopIsolatedChild(t *testing.T, step, cut string) {
	t.Helper()
	root, e := os.Getwd()
	if e != nil || !strings.HasPrefix(filepath.Base(root), "isolated-stop-") {
		t.Fatal("未在父测试的专用目录内")
	}
	data, target := filepath.Join(root, "data"), filepath.Join(root, "output")
	question, reply := stopSample(step)
	s := &trialReplies{answers: []string{reply}}
	a, tr := isolatedApp(t, openExportApp(t, data, target).data, s)
	ctx := t.Context()
	if _, e = a.SetModelSettings(ctx, deepChange()); e != nil {
		t.Fatal(e)
	}
	enableTestKeys(t, a)
	area, revision := "attempts", map[string]uint64{"sending": 2, "received": 3, "clearing": 4}[cut]
	if cut == "writing" || cut == "sealed" {
		area, revision = "attempts-"+cut, 3
	}
	if cut == "saved" {
		area, revision = "chat", 2
		if step == trialWordStep {
			area, revision = "results", 1
		}
	}
	a.data.ObserveTestCommits(func(kind string, rev uint64) {
		if kind == area && rev == revision {
			count := 1
			if cut == "sending" {
				count = 0
			}
			s.check(t, tr, count)
			os.Exit(73)
		}
	})
	if step == trialWordStep {
		f := attachDictionaryNote(t, a, data, target, filepath.Join(root, "vault"), dictionaryNote)
		trial := noteTrial{f, s, tr, f.choose(t)}
		j, _ := trial.receive(t)
		v := trial.pending(t, j)
		if _, e = a.SaveIMEResult(ctx, IMEResultPermit{Decision: imeDecision(t, a), IMEInput: v.IMEInput, ID: v.ID}); e != nil {
			t.Fatal(e)
		}
	} else {
		session := startSession(t, a, "isolated")
		c, _ := isolatedChatPreview(t, a, session, step, question)
		submitIsolatedChat(t, a, c)
		if e = a.runChats(ctx); e != nil {
			t.Fatal(e)
		}
	}
	t.Fatal("未在指定提交处强停")
}

func TestIsolatedHardStop(t *testing.T) {
	if step := os.Getenv("ZHINIAN_TRIAL_STEP"); step != "" {
		stopIsolatedChild(t, step, os.Getenv("ZHINIAN_TRIAL_CUT"))
		return
	}
	for _, step := range []string{policy.Ask, policy.Understand, trialWordStep} {
		for _, cut := range []string{"sending", "writing", "sealed", "received", "saved", "clearing"} {
			t.Run(step+"/"+cut, func(t *testing.T) {
				root := forceIsolatedStop(t, step, cut)
				for i := range 2 {
					resumeIsolatedChild(t, root, step, cut, i)
				}
			})
		}
	}
}

func forceIsolatedStop(t *testing.T, step, cut string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root, e := os.MkdirTemp(t.TempDir(), "isolated-stop-")
	if e != nil {
		t.Fatal("无法分配独立临时目录")
	}
	for _, dir := range []string{"vault", "output", "profile"} {
		if os.Mkdir(filepath.Join(root, dir), 0700) != nil {
			t.Fatal("专用测试目录创建失败")
		}
	}
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestIsolatedHardStop$")
	cmd.Dir = root
	cmd.Env = []string{"ZHINIAN_TRIAL_STEP=" + step, "ZHINIAN_TRIAL_CUT=" + cut}
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP", "TMPDIR"} {
		cmd.Env = append(cmd.Env, key+"="+filepath.Join(root, "profile"))
	}
	var exit *exec.ExitError
	output, e := cmd.CombinedOutput()
	if !errors.As(e, &exit) || exit.ExitCode() != 73 {
		t.Fatal("子进程未到达真实提交点", e)
	}
	if len(output) != 0 {
		t.Fatal("强停子进程留下了输出")
	}
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "profile"))
	return root
}

func resumeIsolatedChild(t *testing.T, root, step, cut string, pass int) {
	t.Helper()
	ctx, data, target := t.Context(), filepath.Join(root, "data"), filepath.Join(root, "output")
	s := &trialReplies{}
	a, tr := isolatedApp(t, openExportApp(t, data, target).data, s)
	defer closeApp(t, a)
	defer a.Stop()
	if step == trialWordStep {
		if _, e := a.data.OpenVault(filepath.Join(root, "vault")); e != nil {
			t.Fatal("合成原件重开失败")
		}
	}
	// 清理第一代已提交，旧槽虽仍带有文字，原回答必须在恢复循环之前就不可读取。
	ids, e := a.data.SnapshotIDs("attempts")
	if e != nil || len(ids) != 1 {
		t.Fatal("尝试数不正确")
	}
	before, e := a.data.ReadSnapshot("attempts", ids[0])
	if e != nil {
		t.Fatal(e)
	}
	if pass == 0 {
		if step != trialWordStep && (cut == "saved" || cut == "clearing") {
			// 正式答案已发布。进度仍是运行中时，另一页也不能再把它标成已取消。
			list, err := a.chatRecords(ctx, "")
			if err != nil || len(list) != 1 || list[0].Job.State != "running" {
				t.Fatal("没有保留强停时的任务修订")
			}
			j := list[0].Job
			stop := ModelCancellation{Job: j.ID, CancelCommand: CancelCommand{RequestKey: strings.Repeat("d", 32), ExpectedRevision: j.Revision, All: true}}
			if _, err = a.CancelChat(ctx, stop); !errors.Is(err, ErrConflict) {
				t.Fatal("正式回答已经提交仍允许停止", err)
			}
			if cut == "saved" {
				revokeIME(t, a, list[0].Read)
				if err := a.runChats(ctx); err != nil {
					t.Fatal(err)
				}
				if _, err := a.ChatTurns(ctx, list[0].Session); !errors.Is(err, ErrDenied) {
					t.Fatal("撤读期间仍交付正式回答")
				}
				if _, err := a.AllowChatRead(ctx, ChatRead{Session: list[0].Session, Decision: imeDecision(t, a)}); err != nil {
					t.Fatal("恢复正式回答读权失败", err)
				}
			}
		}
		if before.Revision != map[string]uint64{"sending": 2, "writing": 2, "sealed": 2, "received": 3, "saved": 3, "clearing": 4, "cleared": 5}[cut] {
			t.Fatal("强停前的尝试代次不符")
		}
		if cut == "writing" || cut == "sealed" {
			dir := filepath.Join(data, "private", "attempts", ids[0])
			alien := filepath.Join(dir, ".writing-response-"+strings.Repeat("b", 64)+"-"+strings.Repeat("c", 64))
			if os.WriteFile(alien, []byte("非本次临时件"), 0600) != nil {
				t.Fatal("无法设置同前缀反例")
			}
			defer func() {
				if b, e := os.ReadFile(alien); e != nil || string(b) != "非本次临时件" {
					t.Fatal("清理改动了归属不明的文件")
				}
			}()
			if step == policy.Ask {
				// 改用普通模式先重开，旧槽外的临时件仍要清，未提交的回答不能用来补账。
				now := time.Now()
				synctest.Test(t, func(t *testing.T) {
					time.Sleep(time.Until(now.Add(time.Second)))
					defer runWorker(t, New(a.data))()
					checkCleared(t, data)
				})
			}
		}
		if cut == "clearing" {
			old, e := os.ReadFile(filepath.Join(data, "private", "attempts", ids[0], "1.json"))
			if e != nil || !bytes.Contains(old, []byte(`"response":`)) || bytes.Contains(before.Body, []byte(`"response":`)) || !bytes.Contains(before.Body, []byte(`"removal":"clearing"`)) {
				t.Fatal("没有到达旧代尚在的新旧交界")
			}
			checkClearingUnreadable(t, a, step)
			// 原模式的后台尚未启动，普通实例也要先完成清理，不能依赖重新启用接收端。
			now := time.Now()
			synctest.Test(t, func(t *testing.T) {
				time.Sleep(time.Until(now.Add(time.Second)))
				defer runWorker(t, New(a.data))()
				checkCleared(t, data)
			})
		}
	}
	if err := a.runChats(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.runModels(ctx); err != nil {
		t.Fatal(err)
	}
	counts, err := a.ListChatJobs(ctx)
	if err != nil || counts.Gap || counts.Overall.Count != 1 || a.ConfirmDelivery(ctx, counts) != nil {
		t.Fatal("无法核实唯一尝试", err)
	}
	if cut == "sending" || cut == "writing" || cut == "sealed" {
		if counts.Overall.Uncertain != 1 || counts.Overall.Total.Missing != 1 {
			t.Fatal("中断的发送未算送达不明")
		}
		enableTestKeys(t, a)
	} else if counts.Overall.Total.Known != "150" || counts.Overall.Uncertain != 0 {
		t.Fatal("已有回执的读数丢失")
	}
	if step == trialWordStep {
		checkResumedWords(t, a, data, cut, pass)
	} else {
		checkResumedChat(t, a, step, cut, counts)
	}
	checkCleared(t, data)
	after, e := a.data.ReadSnapshot("attempts", ids[0])
	if e != nil || pass == 1 && before.Revision != after.Revision {
		t.Fatal("重启再次写入相同回执")
	}
	expectEmptyIME(t, target)
	s.check(t, tr, 0)
}

func checkClearingUnreadable(t *testing.T, a *App, step string) {
	t.Helper()
	ctx := t.Context()
	check := func(req model.Request) {
		if raw, _, e := model.ReadResponse(ctx, a.data, a.policy, req); e == nil || raw != "" {
			t.Fatal("重新暴露旧槽正文")
		}
	}
	if step == trialWordStep {
		list, e := a.modelRecords(ctx)
		if e != nil || len(list) != 1 {
			t.Fatal("缺原笔记签收")
		}
		r := list[0]
		e = a.withModelInput(ctx, r.Selection, func(in modelInput) error {
			req := in.request(r.Recipient)
			req.Job, req.Approval = r.Job.ID, r.Job.Approval
			check(req)
			return nil
		})
		if e != nil {
			t.Fatal(e)
		}
		return
	}
	records, e := a.chatRecords(ctx, "")
	if e != nil || len(records) != 1 {
		t.Fatal("缺原会话签收")
	}
	req, _, e := a.restoreChat(ctx, records[0])
	if e != nil {
		t.Fatal(e)
	}
	check(req)
}

func checkResumedChat(t *testing.T, a *App, step, cut string, jobs ChatJobs) {
	t.Helper()
	if len(jobs.Jobs) != 1 || jobs.Jobs[0].Step != step {
		t.Fatal("会话任务数错误")
	}
	id := jobs.Jobs[0].Session
	view := trialTurns(t, a, id, 1)
	item := view.Turns[0]
	question, answer := stopSample(step)
	if cut == "sending" || cut == "writing" || cut == "sealed" {
		if item.Task.State != "unknown" || item.Answer != "" || item.Hint != nil {
			t.Fatal("送达不明却出现回答")
		}
		cmd, v := isolatedChatPreview(t, a, id, step, question)
		if !v.Pending {
			t.Fatal("换接收端可绕过送达不明")
		}
		if _, e := a.SubmitChat(t.Context(), cmd); e == nil {
			t.Fatal("重新派发送达不明的轮次")
		}
		return
	}
	if item.Task.State != "completed" || item.Task.Cancelled || step == policy.Ask && item.Answer != answer || step == policy.Understand && (item.Hint == nil || item.Hint.Value != "RAW_TRIAL") {
		t.Fatal("未按原回答续验")
	}
	snap, e := a.data.ReadSnapshot("chat", item.Job)
	if e != nil || snap.Revision != 2 {
		t.Fatal("正式消息保存次数错误")
	}
}

func checkResumedWords(t *testing.T, a *App, root, cut string, pass int) {
	t.Helper()
	ctx := t.Context()
	list, e := a.modelRecords(ctx)
	if e != nil || len(list) != 1 {
		t.Fatal("缺少原笔记任务")
	}
	r := list[0]
	if cut == "sending" || cut == "writing" || cut == "sealed" {
		v, e := a.PreviewModel(ctx, r.Selection)
		if e != nil || !v.Pending || r.Job.State != "unknown" {
			t.Fatal("送达不明却没有阻止重发", e)
		}
		cmd := modelDecision(t, a, r.Selection, v)
		cmd.Simulation = false
		if _, e := a.SubmitModel(ctx, ModelSubmission{ModelApproval: cmd, Stage: true, Dispatch: true}); e == nil {
			t.Fatal("重启自动放行相同字段")
		}
		return
	}
	base, err := a.ListIME(ctx)
	if err != nil || base.Revision != 1 {
		t.Fatal("意外修改了词表")
	}
	q := ModelReview{Job: r.Job.ID, Against: IMERef{Version: 1}}
	v, err := a.ModelCandidates(ctx, q)
	if err != nil {
		t.Fatal("原批无法接手", err)
	}
	if pass == 0 {
		if v.Saved != (cut != "received") || len(v.Items) > 0 || v.Read != "" {
			t.Fatal("错误推断正式许可")
		}
		if cut == "received" {
			if _, err = a.SaveIMEResult(ctx, IMEResultPermit{Decision: imeDecision(t, a), IMEInput: v.IMEInput, ID: v.ID}); err != nil {
				t.Fatal("原件重核后保存失败", err)
			}
		}
		if _, err = a.AllowIMEResult(ctx, IMEResultPermit{Decision: imeDecision(t, a), IMEInput: v.IMEInput, ID: v.ID}); err != nil {
			t.Fatal(err)
		}
		v, err = a.ModelCandidates(ctx, q)
	}
	if err != nil || !v.Saved || len(v.Items) != 2 || v.Items[0].Code != "zhong qing yin xing" || a.ConfirmDelivery(ctx, v) != nil {
		t.Fatal("重开没有找到唯一原结果", err)
	}
	snap, e := a.data.ReadSnapshot("results", "word-"+v.ID)
	if e != nil || snap.Revision != 1 {
		t.Fatal("本批正式结果重复保存")
	}
	checkCleared(t, root)
}

// 保存回执和清理尚未写入时暂时失去正式目录。丢失目录不证明此前没有发布。
func TestIsolatedWordSavedBeforeCleanup(t *testing.T) {
	for _, change := range []string{"decline", "revoke"} {
		t.Run(change, func(t *testing.T) {
			root := forceIsolatedStop(t, trialWordStep, "saved")
			ctx, data := t.Context(), filepath.Join(root, "data")
			results := filepath.Join(data, "private", "results")
			parked := filepath.Join(root, "parked")
			if err := os.Rename(results, parked); err != nil {
				t.Fatal(err)
			}
			func() {
				s := &trialReplies{}
				a, wire := isolatedApp(t, openExportApp(t, data, filepath.Join(root, "output")).data, s)
				defer closeApp(t, a)
				defer a.Stop()
				if _, err := a.data.OpenVault(filepath.Join(root, "vault")); err != nil {
					t.Fatal(err)
				}
				list, err := a.modelRecords(ctx)
				if err != nil || len(list) != 1 {
					t.Fatal("缺少原任务", err)
				}
				r := list[0]
				j := r.Job
				lookup := func() model.Outcome {
					o, err := model.Lookup(a.data, j.ID, j.Approval, r.Result)
					if err != nil || o.State != "received" || o.AnswerDigest() == "" {
						t.Fatal("正式结果暂时失联改变了送达证据", err)
					}
					return o
				}
				if !lookup().Staged {
					t.Fatal("未停在结果发布后、清理前")
				}
				q := ModelReview{Job: j.ID, Against: IMERef{Version: 1}}
				if v, e := a.ModelCandidates(ctx, q); e != nil || !v.Interrupted || v.Saved || v.Read != "" || len(v.Items) > 0 {
					t.Fatal("未核实正式结果就交付建议", e)
				}
				if change == "decline" {
					c := ModelCancellation{Job: j.ID, CancelCommand: CancelCommand{RequestKey: strings.Repeat("f", 32), ExpectedRevision: j.Revision, All: true}}
					if _, e := a.CancelModel(ctx, c); !errors.Is(e, ErrConflict) {
						t.Fatal("结果已发布但暂时失联时接受了迟到拒存", e)
					}
				} else {
					revokeIME(t, a, policy.ResponseGrant(j.Approval))
				}
				if err := a.runModels(ctx); err != nil {
					t.Fatal(err)
				}
				if lookup().Staged != (change == "decline") {
					t.Fatal("暂存的保留没有遵循原许可")
				}
				if change == "revoke" {
					checkCleared(t, data)
				}
				s.check(t, wire, 0)
			}()
			if err := os.Rename(parked, results); err != nil {
				t.Fatal(err)
			}
			cut := "saved"
			if change == "revoke" {
				// 撤权清理已经在目录失联期间覆盖了两代。
				cut = "cleared"
			}
			for i := range 2 {
				resumeIsolatedChild(t, root, trialWordStep, cut, i)
			}
		})
	}
}
