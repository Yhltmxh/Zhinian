package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/model"
)

func TestOfflineRevokeWhileWaiting(t *testing.T) {
	for _, change := range []string{"dispatch", "tag", "directory", "edit"} {
		t.Run(change, func(t *testing.T) {
			f, q, _ := setupModelPreview(t)
			a, ctx := f.a, t.Context()
			a.imeDemo = true
			j := submitted(t, a, offlineDecision(t, a, q))
			var count int
			a.transfer = func(model.Recipient, string, func(string) error) func(context.Context) model.Reply {
				count++
				return func(work context.Context) model.Reply {
					// 等待时允许另一个窗口编辑文件、核对进度或撤权，不能持锁等响应。
					if list := jobsPanel(t, a); list.Jobs[0].State != "running" {
						t.Fatal("在途进度不符")
					}
					if change == "edit" {
						if err := os.WriteFile(f.file, []byte(dictionaryNote+"externally changed"), 0600); err != nil {
							t.Fatal("等待期间没有释放原件", err)
						}
					} else {
						grant := map[string]string{"dispatch": j.Approval, "directory": q.Read, "tag": q.Fields[1].Grant}[change]
						revokeIME(t, a, grant)
						if !errors.Is(work.Err(), context.Canceled) {
							t.Fatal("撤销没有中断在途等待")
						}
					}
					return model.Reply{Finish: "stop", Content: exampleAnswer, Usage: `{"total_tokens":40}`}
				}
			}
			if err := a.runModels(ctx); err != nil {
				t.Fatal(err)
			}
			current := jobsPanel(t, a)
			if count != 1 || current.Usage.All.Total.Known != "40" {
				t.Fatal("撤权后漏记已接收用量")
			}
			v, err := a.ModelCandidates(ctx, ModelReview{Job: j.ID, Against: f.base})
			if change == "dispatch" {
				if err != nil || len(v.Items) != 2 || a.ConfirmDelivery(ctx, v) != nil {
					t.Fatal("只撤派发不应阻止合格结果的本地核对", err)
				}
				return
			}
			if err == nil || len(v.Items) != 0 || current.Jobs[0].State != "restricted" {
				t.Fatal("已失权仍可核对旧结果")
			}
			if change != "tag" {
				return
			}
			newTag, err := a.AllowIMEField(ctx, IMEFieldPermit{IMENote: f.note, Field: q.Fields[1].ID, Decision: imeDecision(t, a)})
			if err != nil {
				t.Fatal(err)
			}
			stale := IMEInput{Task: j.ID, Mode: "offline", Selection: q}
			q = stale.clone().Selection
			q.Fields[1].Grant = newTag.ID
			resume := offlineDecision(t, a, q)
			r, err := a.SubmitModel(ctx, resume)
			if err != nil || r.ID != j.ID || r.State != "waiting_review" || r.Revision <= current.Jobs[0].Revision {
				t.Fatal("重选未按新用途在原任务本地续验", err)
			}
			if _, err := a.IMECandidates(ctx, IMECandidateQuery{IMEInput: stale, Against: f.base}); err == nil {
				t.Fatal("旧许可复活")
			}
			v, err = a.ModelCandidates(ctx, ModelReview{Job: j.ID, Against: f.base})
			if err != nil || len(v.Items) != 2 || v.Selection.Fields[1].Grant != newTag.ID || a.ConfirmDelivery(ctx, v) != nil {
				t.Fatal("没有用新用途复用", err)
			}
			if count != 1 || jobsPanel(t, a).Usage.All.Total.Known != "40" {
				t.Fatal("恢复重复请求")
			}
		})
	}
}

func TestOfflineResponses(t *testing.T) {
	for _, x := range []struct {
		name, answer, finish, usage, state, total string
		items                                     int
	}{
		{"empty", "[]", "stop", "", "waiting_review", "", 0},
		{"no_code", `[{"ref":"s1","kind":"word","text":"重庆银行","code":""}]`, "stop", `{"total_tokens":0}`, "waiting_review", "0", 1},
		{"bad_reference", `[{"ref":"s9","kind":"word","text":"重庆银行","code":""}]`, "stop", `{"total_tokens":40}`, "invalid", "40", 0},
		{"action", `[{"ref":"s1","kind":"word","text":"重庆银行","code":"","action":"export"}]`, "stop", `{"total_tokens":40}`, "invalid", "40", 0},
		{"mixed", strings.Replace(exampleAnswer, "znpg", "!bad", 1), "stop", `{"total_tokens":40}`, "invalid", "40", 0},
		{"length", exampleAnswer, "length", `{"total_tokens":40}`, "invalid", "40", 0},
		{"timeout", exampleAnswer, "timeout", "", "unknown", "", 0},
		{"limit", exampleAnswer, "limit", `{"total_tokens":0}`, "limited", "0", 0},
		{"omitted", exampleAnswer, "stop", `{"cost":"secret"}`, "waiting_review", "", 2},
	} {
		t.Run(x.name, func(t *testing.T) {
			f, q, _ := setupModelPreview(t)
			a, ctx := f.a, t.Context()
			a.imeDemo = true
			a.fixture = x.answer
			j := submitted(t, a, offlineDecision(t, a, q))
			var late func(string) error
			count := 0
			a.transfer = func(_ model.Recipient, _ string, usage func(string) error) func(context.Context) model.Reply {
				count++
				late = usage
				return func(context.Context) model.Reply {
					return model.Reply{Content: x.answer, Finish: x.finish, Usage: x.usage}
				}
			}
			if err := a.runModels(ctx); err != nil {
				t.Fatal(err)
			}
			panel := jobsPanel(t, a)
			if panel.Jobs[0].State != x.state || panel.Usage.All.Total.Known != x.total || panel.Usage.All.Count != 1 {
				t.Fatal("用量与结果状态不符", panel.Jobs[0].State)
			}
			v, err := a.ModelCandidates(ctx, ModelReview{Job: j.ID, Against: f.base})
			if (err == nil) != (x.state == "waiting_review") || len(v.Items) != x.items {
				t.Fatal("候选不符", err)
			}
			if x.state == "unknown" || x.name == "omitted" {
				for range 2 {
					if err := late(`{"total_tokens":40}`); err != nil {
						t.Fatal(err)
					}
				}
				now := jobsPanel(t, a)
				if err := a.ConfirmDelivery(ctx, panel); !errors.Is(err, ErrConflict) || a.ConfirmDelivery(ctx, now) != nil {
					t.Error("补报后未按最新用量交付任务清单", err)
				}
				if now.Jobs[0] != panel.Jobs[0] || now.Usage.All.Total.Known != "40" || now.Usage.All.Count != 1 || now.Usage.All.Input.Missing != 1 {
					t.Fatal("补报改变了终态或重复计量")
				}
			}
			preview, err := a.PreviewModel(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			again := ModelSubmission{ModelApproval: modelDecision(t, a, q, preview), Dispatch: true}
			if x.state == "invalid" || x.state == "limited" {
				if preview.Retry == "" {
					t.Fatal("未提示重批风险")
				}
				if _, err := a.SubmitModel(ctx, again); err == nil {
					t.Fatal("未确认风险即可重复调用")
				}
				again.Retry = preview.Retry
				renewed := submitted(t, a, again)
				if renewed.ID == j.ID {
					t.Fatal("重批使用旧任务号")
				}
			} else if x.state == "unknown" {
				if !preview.Pending {
					t.Fatal("未决仍可另批")
				}
				if _, err := a.SubmitModel(ctx, again); err == nil {
					t.Fatal("未知时允许换键")
				}
			}
			if count != 1 {
				t.Fatal("自动重发")
			}
			expectEmptyIME(t, f.target)
		})
	}
}

func TestOfflineMissingAttemptStopsNewService(t *testing.T) {
	for _, where := range []string{"running", "unknown"} {
		t.Run(where, func(t *testing.T) {
			f, q, _ := setupModelPreview(t)
			a, ctx := f.a, t.Context()
			a.imeDemo = true
			j := submitted(t, a, offlineDecision(t, a, q))
			if where == "unknown" {
				a.transfer = func(model.Recipient, string, func(string) error) func(context.Context) model.Reply {
					return func(context.Context) model.Reply { return model.Reply{Finish: "timeout"} }
				}
				if err := a.runModels(ctx); err != nil {
					t.Fatal(err)
				}
				report := jobsPanel(t, a)
				id := report.Usage.Tasks[0].Attempt
				// 只在独立副本中移走这次尝试，保留任务和批准，模拟目录缺失。
				if err := os.Rename(filepath.Join(f.data, "private", "attempts", id), filepath.Join(f.data, "isolated")); err != nil {
					t.Fatal(err)
				}
			} else {
				r, err := a.readModel(j.ID)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = a.saveModel(r, "running"); err != nil {
					t.Fatal(err)
				}
				if err = a.runModels(ctx); err != nil {
					t.Fatal(err)
				}
				r, err = a.readModel(j.ID)
				if err != nil || r.Job.State == "not_sent" {
					t.Error("仅凭尝试缺失判未发", err)
				}
			}
			set := modelChange()
			set.ExpectedRevision = 1
			set.RequestKey = secondKey
			set.Profiles.Global.Name = "other"
			if _, err := a.SetModelSettings(ctx, set); err != nil {
				t.Fatal(err)
			}
			a.transfer = func(model.Recipient, string, func(string) error) func(context.Context) model.Reply {
				t.Fatal("失去尝试证据后换模型重发")
				return nil
			}
			if v, err := a.PreviewModel(ctx, q); err == nil {
				retry := ModelSubmission{ModelApproval: modelDecision(t, a, q, v), Dispatch: true, Retry: v.Retry}
				if _, err := a.SubmitModel(ctx, retry); err == nil {
					t.Error("未排除重叠仍签收")
				}
				if err := a.runModels(ctx); err != nil && !errors.Is(err, ErrStorage) {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestOfflineReuseBindsCommandKey(t *testing.T) {
	f, q, _ := setupModelPreview(t)
	a, ctx := f.a, t.Context()
	a.imeDemo = true
	j := submitted(t, a, offlineDecision(t, a, q))
	if err := a.runModels(ctx); err != nil {
		t.Fatal(err)
	}
	reuse := offlineDecision(t, a, q)
	r, err := a.SubmitModel(ctx, reuse)
	if err != nil || r.ID != j.ID {
		t.Fatal(err)
	}
	set := modelChange()
	set.ExpectedRevision = 1
	set.RequestKey = secondKey
	set.Profiles.Global.Name = "other"
	if _, err := a.SetModelSettings(ctx, set); err != nil {
		t.Fatal(err)
	}
	altered := offlineDecision(t, a, q)
	altered.RequestKey = reuse.RequestKey
	if _, err := a.SubmitModel(ctx, altered); !errors.Is(err, ErrConflict) {
		t.Error("已成功复用的命令键仍可换参派发", err)
	}
	again, err := a.SubmitModel(ctx, reuse)
	if err != nil || again != r {
		t.Fatal("丢失复用回执后查不到原任务", err)
	}
}

// 已接管与缺少尝试要分别记账。模拟响应刚落稳后记录被移走，再恢复原件。
func TestOfflineMissingReceiptReconcile(t *testing.T) {
	f, q, _ := setupModelPreview(t)
	a, ctx := f.a, t.Context()
	a.imeDemo = true
	j := submitted(t, a, offlineDecision(t, a, q))
	r, err := a.readModel(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	r, err = a.saveModel(r, "running")
	if err != nil {
		t.Fatal(err)
	}
	a.inFlight = modelFlight{approval: r.Job.Approval}
	wait, err := a.handoffModel(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wait(ctx); err != nil {
		t.Fatal(err)
	}
	a.inFlight = modelFlight{}
	ids, err := a.data.SnapshotIDs("attempts")
	if err != nil || len(ids) != 1 {
		t.Fatal(err)
	}
	file := filepath.Join(f.data, "private", "attempts", ids[0])
	temp := filepath.Join(f.data, "isolated")
	if err = os.Rename(file, temp); err != nil {
		t.Fatal(err)
	}
	if state, err := a.settleModel(ctx, &r, false, nil); err != nil || state != "unverified" {
		t.Fatal("已接管而缺记录时误判未发", state, err)
	}
	if err = a.runModels(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := a.ListModelJobs(ctx)
	if err != nil || !list.Gap || len(list.Jobs) != 1 || list.Jobs[0].State != "unverified" {
		t.Error("缺口不可见", err)
	}
	if err = os.Rename(temp, file); err != nil {
		t.Fatal(err)
	}
	a.transfer = func(model.Recipient, string, func(string) error) func(context.Context) model.Reply {
		t.Fatal("恢复重新调用")
		return nil
	}
	if err = a.runModels(ctx); err != nil {
		t.Fatal(err)
	}
	list, err = a.ListModelJobs(ctx)
	if err != nil || len(list.Jobs) != 1 || list.Jobs[0].State != "waiting_review" || list.Usage.All.Total.Known != "150" {
		t.Fatal("恢复证据后仍无法续验", err)
	}
}

func TestOfflineInvalidAfterReselection(t *testing.T) {
	f, q, _ := setupModelPreview(t)
	a, ctx := f.a, t.Context()
	a.imeDemo = true
	a.fixture = `[{"ref":"s9","kind":"word","text":"重庆银行","code":""}]`
	j := submitted(t, a, offlineDecision(t, a, q))
	a.transfer = func(model.Recipient, string, func(string) error) func(context.Context) model.Reply {
		return func(context.Context) model.Reply {
			revokeIME(t, a, q.Fields[1].Grant)
			return model.Reply{Finish: "stop", Content: a.fixture, Usage: `{"total_tokens":40}`}
		}
	}
	if err := a.runModels(ctx); err != nil {
		t.Fatal(err)
	}
	tag, err := a.AllowIMEField(ctx, IMEFieldPermit{IMENote: f.note, Field: q.Fields[1].ID, Decision: imeDecision(t, a)})
	if err != nil {
		t.Fatal(err)
	}
	q.Fields[1].Grant = tag.ID
	after, err := a.SubmitModel(ctx, offlineDecision(t, a, q))
	if err != nil || after.ID != j.ID || after.State != "invalid" {
		t.Fatal("重选未登记不合格回答", err)
	}
	panel := jobsPanel(t, a)
	if panel.Usage.All.Total.Known != "40" || panel.Usage.All.Count != 1 || offlineDecision(t, a, q).Retry == "" {
		t.Fatal("重选丢失用量或再次批准依据")
	}
}

func TestOfflineReuseOnly(t *testing.T) {
	f, q, _ := setupModelPreview(t)
	a, ctx := f.a, t.Context()
	a.imeDemo = true
	cmd := offlineDecision(t, a, q)
	cmd.Dispatch, cmd.Reuse = false, strings.Repeat("c", 64)
	if _, err := a.SubmitModel(ctx, cmd); !errors.Is(err, ErrConflict) || len(jobsPanel(t, a).Jobs) != 0 {
		t.Fatal("只复用原回答却启动新任务", err)
	}
	j := submitted(t, a, offlineDecision(t, a, q))
	if err := a.runModels(ctx); err != nil {
		t.Fatal(err)
	}
	cmd = offlineDecision(t, a, q)
	cmd.Reuse = j.ID
	if _, err := a.SubmitModel(ctx, cmd); !errors.Is(err, ErrInvalid) {
		t.Fatal("同一确认可同时派发与复用", err)
	}
	cmd.Dispatch = false
	wrong := cmd
	wrong.Reuse = strings.Repeat("f", 64)
	if _, err := a.SubmitModel(ctx, wrong); !errors.Is(err, ErrConflict) {
		t.Fatal("未核对复用任务号", err)
	}
	for range 2 {
		if used, err := a.SubmitModel(ctx, cmd); err != nil || used.ID != j.ID || used.State != "waiting_review" {
			t.Fatal("未复用已有任务", err)
		}
	}
	if panel := jobsPanel(t, a); len(panel.Jobs) != 1 || panel.Usage.All.Count != 1 {
		t.Fatal("复用新增派发")
	}
}
