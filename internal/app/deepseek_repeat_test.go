package app

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 每份强停副本只有一个会话任务。重开时不启动执行循环，由测试分别安排清理与恢复。
func reopenTrialTurn(t *testing.T, root string, replies *trialReplies) (*App, *model.Trial, chatRecord) {
	t.Helper()
	a, wire := isolatedApp(t, openExportApp(t, filepath.Join(root, "data"), filepath.Join(root, "output")).data, replies)
	t.Cleanup(func() {
		a.Stop()
		closeApp(t, a)
	})
	list, err := a.chatRecords(t.Context(), "")
	if err != nil || len(list) != 1 {
		t.Fatal("缺少原任务", err)
	}
	return a, wire, list[0]
}

// 暂存失效、原消息还没找回来时，另开会话和重配凭据都不能抹掉原回执。
// 放回的是正式回答时才解除提示。放回的只有问题时须继续提示。
func TestIsolatedRetryDuringMissingTurn(t *testing.T) {
	for _, step := range []string{policy.Ask, policy.Understand} {
		for _, cut := range []string{"received", "saved", "clearing"} {
			t.Run(step+"/"+cut, func(t *testing.T) {
				root := forceIsolatedStop(t, step, cut)
				ctx, data := t.Context(), filepath.Join(root, "data")
				s := &trialReplies{}
				a, wire, r := reopenTrialTurn(t, root, s)
				path, parked := filepath.Join(data, "private", "chat", r.Job.ID), filepath.Join(root, "unavailable")
				if err := os.Rename(path, parked); err != nil {
					t.Fatal(err)
				}
				revokeIME(t, a, policy.ResponseGrant(r.Job.Approval))
				a.checkResponses(ctx)
				checkCleared(t, data)
				enableTestKeys(t, a)
				id := startSession(t, a, "isolated")
				q, _ := stopSample(step)
				cmd, v := isolatedChatPreview(t, a, id, step, q)
				cmd.Retry = ""
				if _, err := a.SubmitChat(ctx, cmd); err == nil {
					t.Fatal("原消息失联时换会话免确认风险签收了同一句")
				}
				if v.Pending || v.Retry == "" {
					t.Fatal("已确认送达但无法取回时缺少风险提示")
				}
				if err := os.Rename(parked, path); err != nil {
					t.Fatal(err)
				}
				if err := a.runChats(ctx); err != nil {
					t.Fatal(err)
				}
				_, next := isolatedChatPreview(t, a, id, step, q)
				if next.Pending || (next.Retry != "") != (cut == "received") {
					t.Fatal("未按放回的原始消息核实重复风险")
				}
				report, err := model.UsageReport(ctx, a.data)
				if err != nil || len(report.Tasks) != 1 || report.All.Total.Known != "150" {
					t.Fatal("原送达核账改变", err)
				}
				s.check(t, wire, 0)
			})
		}
	}
}

// 真实保存流程先落决定再保存正文。单独停在两者之间，不能把决定当成正式结果。
func (f noteTrial) approveBeforeWrite(t *testing.T, j ModelJob) IMEResultPermit {
	t.Helper()
	ctx, a := t.Context(), f.a
	v := f.pending(t, j)
	r, err := a.readModel(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	c := IMEResultPermit{Decision: imeDecision(t, a), ID: v.ID, IMEInput: v.IMEInput}
	raw, err := json.Marshal(c.IMEInput)
	if err != nil {
		t.Fatal(err)
	}
	cmd := c.command(policy.Store)
	cmd.WordInput = checksum(raw)
	cmd.Source, cmd.Collection, cmd.Records = "ime-result", c.Mode, []string{r.WordRecord}
	if _, fresh, err := a.policy.Decide(ctx, cmd); err != nil || !fresh {
		t.Fatal("无法落稳保存决定", err)
	}
	return c
}

func requireWordRetry(t *testing.T, a *App, q IMEMaterials) ModelSubmission {
	t.Helper()
	ctx := t.Context()
	v, err := a.PreviewModel(ctx, q)
	if err != nil || a.ConfirmDelivery(ctx, v) != nil {
		t.Fatal("无法预览原选材", err)
	}
	cmd := ModelSubmission{ModelApproval: modelDecision(t, a, q, v), Dispatch: true, Stage: true}
	cmd.Simulation = false
	if _, err := a.SubmitModel(ctx, cmd); err == nil {
		t.Fatal("未确认风险就可按同一选材再发")
	}
	if v.Pending || v.Existing != "" || v.Retry == "" {
		t.Fatal("结果不可取回时误报复用或遗漏重复风险")
	}
	cmd.Retry = v.Retry
	return cmd
}

func TestIsolatedRetryDuringMissingResult(t *testing.T) {
	// 进程强停后内存凭据失效，只有原进程内的两个时点能复验同一凭据。
	for _, tc := range []struct{ cut, key string }{
		{"approved", "same"}, {"approved", "rotate"},
		{"released", "same"}, {"released", "rotate"},
		{"saved", "rotate"},
	} {
		t.Run(tc.cut+"/"+tc.key, func(t *testing.T) {
			cut, rotate := tc.cut, tc.key == "rotate"
			ctx := t.Context()
			var f noteTrial
			var j ModelJob
			sent := 1
			if cut == "saved" {
				root := forceIsolatedStop(t, trialWordStep, cut)
				data := filepath.Join(root, "data")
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
				f = noteTrial{noteCase: noteCase{a: a, data: data}, selection: list[0].Selection, replies: s, wire: wire}
				j = list[0].Job
				sent = 0
			} else {
				f = trialNoteCase(t, trialObject)
				j, _ = f.receive(t)
			}
			a := f.a
			path, parked := filepath.Join(f.data, "private", "results"), filepath.Join(f.data, "unavailable")
			if cut == "approved" {
				f.approveBeforeWrite(t, j)
			} else {
				if cut == "released" {
					f.authorize(t, f.pending(t, j))
				}
				if err := os.Rename(path, parked); err != nil {
					t.Fatal(err)
				}
			}
			if cut != "released" {
				f.change(t, j, "stage")
				if err := a.runModels(ctx); err != nil {
					t.Fatal(err)
				}
			}
			checkCleared(t, f.data)
			original, e := a.readModel(j.ID)
			if e != nil {
				t.Fatal(e)
			}
			out, e := model.Lookup(a.data, j.ID, j.Approval, original.Result)
			if e != nil || out.Staged || out.NeedsCheck != (cut != "released") {
				t.Fatal("无法区分结果暂时失联与已经核清", e)
			}
			if cut != "released" {
				a.checkResponses(ctx)
				checkCleanupWarning(t, a, true)
			}
			if rotate {
				enableTestKeys(t, a)
			}
			confirmed := requireWordRetry(t, a, f.selection)
			f.replies.check(t, f.wire, sent)
			if cut != "approved" {
				if err := os.Rename(parked, path); err != nil {
					t.Fatal(err)
				}
				if err := a.runModels(ctx); err != nil {
					t.Fatal(err)
				}
				out, e := model.Lookup(a.data, j.ID, j.Approval, original.Result)
				if e != nil || out.NeedsCheck || out.Staged {
					t.Fatal("放回原件后没有解除待核状态", e)
				}
				a.checkResponses(ctx)
				checkCleanupWarning(t, a, false)
				if _, e := a.SubmitModel(ctx, confirmed); e == nil {
					t.Fatal("恢复正式结果后仍可用旧风险批准重发")
				}
				v, e := a.PreviewModel(ctx, f.selection)
				if e != nil || v.Pending || v.Retry != "" || (!rotate && v.Existing != j.ID) || (rotate && v.Existing != "") {
					t.Fatal("恢复原结果后没有重新核对复用和风险", e)
				}
				f.replies.check(t, f.wire, sent)
				return
			}
			f.replies.mu.Lock()
			f.replies.answers = append(f.replies.answers, `{"candidates":[]}`)
			f.replies.mu.Unlock()
			fresh := submitted(t, a, confirmed)
			if fresh.ID == j.ID {
				t.Fatal("另批风险后误复用失联结果")
			}
			if err := a.runModels(ctx); err != nil {
				t.Fatal(err)
			}
			if panel := jobsPanel(t, a); panel.Gap || panel.Usage.All.Total.Known != "302" || len(panel.Jobs) != 2 {
				t.Fatal("原、新尝试没有分别核账")
			}
			latest, e := a.readModel(fresh.ID)
			if e != nil {
				t.Fatal(e)
			}
			v := f.pending(t, latest.Job)
			c := IMEResultPermit{Decision: imeDecision(t, a), ID: v.ID, IMEInput: v.IMEInput}
			saved, e := a.SaveIMEResult(ctx, c)
			if e != nil || saved.ID == "" {
				t.Fatal("另批的结果没有独立保存", e)
			}
			c.Decision = imeDecision(t, a)
			read, e := a.AllowIMEResult(ctx, c)
			if e != nil || read.ID == saved.ID {
				t.Fatal("另批结果无法另准阅读", e)
			}
			got, e := a.ModelCandidates(ctx, ModelReview{Job: fresh.ID, Against: f.base})
			if e != nil || got.Task != fresh.ID || got.Read != read.ID || !got.Saved || got.Items == nil || len(got.Items) != 0 || a.ConfirmDelivery(ctx, got) != nil {
				t.Fatal("无法核实另批的空建议", e)
			}
			if _, e := a.ModelCandidates(ctx, ModelReview{Job: j.ID, Against: f.base}); e == nil {
				t.Fatal("新结果冒充旧回答")
			}
			f.replies.check(t, f.wire, 2)
		})
	}
}

// 预览和登记时能核对的正式建议，在发送意图提交后可能刚好被移走。反向也须拒绝过时的风险决定。
func TestIsolatedRetryRechecksPublicationAtHandoff(t *testing.T) {
	for _, move := range []string{"lose", "restore"} {
		t.Run(move, func(t *testing.T) {
			f := trialNoteCase(t, trialObject)
			a, ctx := f.a, t.Context()
			j, _ := f.receive(t)
			f.authorize(t, f.pending(t, j))
			f.change(t, j, "key")
			path, parked := filepath.Join(f.data, "private", "results"), filepath.Join(f.data, "unavailable")
			if move == "restore" {
				if err := os.Rename(path, parked); err != nil {
					t.Fatal(err)
				}
				path, parked = parked, path
			}
			cmd := f.preview(t)
			if cmd.Reuse != "" || (cmd.Retry != "") != (move == "restore") {
				t.Fatal("预览与当前正式结果不符")
			}
			next := submitted(t, a, cmd)
			changed := false
			a.data.ObserveTestCommits(func(area string, rev uint64) {
				if area == "attempts" && rev == 2 {
					if err := os.Rename(path, parked); err != nil {
						t.Fatal(err)
					}
					changed = true
				}
			})
			if err := a.runModels(ctx); err != nil || !changed {
				t.Fatal("未停在交接前", err)
			}
			f.replies.check(t, f.wire, 1)
			r, e := a.readModel(next.ID)
			if e != nil || r.Job.State != "not_sent" || jobsPanel(t, a).Usage.All.Total.Known != "150" {
				t.Fatal("拒绝交接后没有按原尝试核账", e)
			}
		})
	}
}
