package app

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func offlineDecision(t *testing.T, a *App, q IMEMaterials) ModelSubmission {
	t.Helper()
	v, err := a.PreviewModel(t.Context(), q)
	if err != nil || !v.Offline || a.ConfirmDelivery(t.Context(), v) != nil {
		t.Fatal("合成样本未提供独立的离线试用入口", err)
	}
	return ModelSubmission{ModelApproval: modelDecision(t, a, q, v), Dispatch: true, Retry: v.Retry}
}

func submitted(t *testing.T, a *App, c ModelSubmission) ModelJob {
	t.Helper()
	j, err := a.SubmitModel(t.Context(), c)
	if err != nil || j.State != "queued" || j.Revision != 1 || !grantName.MatchString(j.Approval) || !digestID.MatchString(j.ID) {
		t.Fatal("未签收", err)
	}
	return j
}

func jobsPanel(t *testing.T, a *App) ModelJobs {
	t.Helper()
	v, err := a.ListModelJobs(t.Context())
	if err != nil || !v.Simulation || !v.Usage.Simulation {
		t.Fatal("查离线任务失败", err)
	}
	ensureOmitted(t, v, "重庆", "PostgreSQL", "znpg", "原文", "其他标记", "内部样本", "合成编号", "正文", "api_key", "cost", "completion_tokens")
	return v
}

// 只有甲有一份固定回答。两行分别对应甲乙，两列分别统计同步接管和实收。
func countOffline(t *testing.T, recipient model.Recipient, q IMEMaterials, j ModelJob, counts *[2][2]int) model.Transfer {
	return func(r model.Recipient, body string, late func(string) error) func(context.Context) model.Reply {
		i := 0
		if r != recipient {
			i = 1
		}
		counts[i][0]++
		if i == 1 || counts[i][0] != 1 {
			t.Fatal("乙或多余请求接管")
		}
		for _, marker := range []string{"其他标记", "合成编号", "内部样本", "正文", "别名", "znpg", j.Approval, j.ID, q.Note, q.Read, "NOT_EMAIL"} {
			if strings.Contains(body, marker) {
				t.Error("传入非选材料")
			}
		}
		if strings.Count(body, "重庆银行接口联调") != 1 || strings.Count(body, "PostgreSQL") != 1 {
			t.Error("缺少选材")
		}
		return func(context.Context) model.Reply {
			counts[i][1]++
			return model.Reply{Finish: "stop", Content: exampleAnswer, Usage: `{"prompt_tokens":120,"completion_tokens":30,"cost":"NOT_PRICE"}`}
		}
	}
}

func TestOfflineSubmitAndReuse(t *testing.T) {
	f, q, v := setupModelPreview(t)
	ctx, a := t.Context(), f.a
	c := ModelSubmission{ModelApproval: modelDecision(t, a, q, v), Dispatch: true}
	if _, err := a.SubmitModel(ctx, c); !errors.Is(err, ErrDenied) {
		t.Fatal("普通实例能够派发", err)
	}
	a.imeDemo = true
	if _, err := a.ApproveModel(ctx, c.ModelApproval); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SubmitModel(ctx, c); err == nil {
		t.Fatal("演示批准可直接派发")
	}
	c = offlineDecision(t, a, q)
	for _, change := range []func(*ModelSubmission){
		func(c *ModelSubmission) { c.Dispatch = false }, func(c *ModelSubmission) { c.Simulation = false },
		func(c *ModelSubmission) { c.Ticket.Expires++ }, func(c *ModelSubmission) { c.Scope = strings.Repeat("f", 64) },
		func(c *ModelSubmission) { c.Selection.Fields = c.Selection.Fields[:1] },
	} {
		bad := c
		change(&bad)
		if _, err := a.SubmitModel(ctx, bad); err == nil {
			t.Fatal("错误的预览获准派发")
		}
	}
	if list := jobsPanel(t, a); len(list.Jobs) != 0 || list.Usage.All.Count != 0 {
		t.Fatal("批准之前产生尝试")
	}
	var wg sync.WaitGroup
	var jobs [2]ModelJob
	for i := range jobs {
		wg.Go(func() {
			j, err := a.SubmitModel(ctx, c)
			if err != nil {
				t.Error(err)
			}
			jobs[i] = j
		})
	}
	wg.Wait()
	j := jobs[0]
	if j != jobs[1] || j.State != "queued" || j.Revision != 1 {
		t.Fatal("并发未复用原签收")
	}
	bad := c
	bad.Scope = strings.Repeat("a", 64)
	if _, err := a.SubmitModel(ctx, bad); !errors.Is(err, ErrConflict) {
		t.Fatal("同键改参", err)
	}
	if v := jobsPanel(t, a); len(v.Jobs) != 1 || v.Usage.All.Count != 0 {
		t.Fatal("签收提前执行")
	}
	counts := [2][2]int{}
	a.transfer = countOffline(t, v.Recipient, q, j, &counts)
	set := modelChange()
	set.RequestKey = secondKey
	set.ExpectedRevision = 1
	set.Profiles.Global.Name = "other"
	if _, err := a.SetModelSettings(ctx, set); err != nil {
		t.Fatal(err)
	}
	if err := a.runModels(ctx); err != nil {
		t.Fatal(err)
	}
	panel := jobsPanel(t, a)
	if len(panel.Jobs) != 1 || panel.Jobs[0].ID != j.ID || panel.Jobs[0].State != "waiting_review" || panel.Jobs[0].Revision != 3 || panel.Usage.All.Count != 1 || panel.Usage.All.Total.Known != "150" || counts != [2][2]int{{1, 1}, {0, 0}} {
		t.Fatal("默认切换后原任务没有正确完成", counts, panel.Jobs[0].State)
	}
	if again, err := a.SubmitModel(ctx, c); err != nil || again != panel.Jobs[0] {
		t.Fatal("丢回执后未查回同一任务", err)
	}
	picked, err := a.ModelCandidates(ctx, ModelReview{Job: j.ID, Against: f.base})
	if err != nil || picked.Mode != "offline" || picked.Task != j.ID || len(picked.Items) != 2 || picked.Items[0].Text != "重庆银行" || len(picked.Items[1].Relations) == 0 || a.ConfirmDelivery(ctx, picked) != nil {
		t.Fatal("无法接手原任务候选", err)
	}
	query := IMECandidateQuery{IMEInput: picked.IMEInput, Against: f.base}
	saved := preparedReview(t, a, query)
	if _, err := a.ReviewIME(ctx, reviewCmd(saved, 2, "hold", "b")); err != nil {
		t.Fatal(err)
	}
	query.Codes = []string{"chong qing yin hang", "pgx"}
	if changed, err := a.IMECandidates(ctx, query); err != nil || changed.Items[1].State != "held" || changed.Items[1].Code != "pgx" {
		t.Fatal("本地纠码未复用", err)
	}
	set = modelChange()
	set.ExpectedRevision = 2
	set.RequestKey = strings.Repeat("e", 32)
	if _, err := a.SetModelSettings(ctx, set); err != nil {
		t.Fatal(err)
	}
	renew := offlineDecision(t, a, q)
	before := jobsPanel(t, a).Head
	if again, err := a.SubmitModel(ctx, renew); err != nil || again.ID != j.ID {
		t.Fatal("未按实际配置复用已有结果", err)
	}
	if err := a.runModels(ctx); err != nil {
		t.Fatal(err)
	}
	if v := jobsPanel(t, a); v.Head != before || len(v.Jobs) != 1 || v.Usage.All.Total.Known != "150" || counts != [2][2]int{{1, 1}, {0, 0}} {
		t.Fatal("复用结果重复授权、派发或计量")
	}
	for _, tamper := range []func(*IMEInput){
		func(v *IMEInput) { v.Task = strings.Repeat("0", 64) }, func(v *IMEInput) { v.Mode = "sample" }, func(v *IMEInput) { v.Selection.Fields = v.Selection.Fields[:1] },
	} {
		bad := query
		tamper(&bad.IMEInput)
		if _, err := a.IMECandidates(ctx, bad); err == nil {
			t.Fatal("混用了结果来源")
		}
	}
}

func TestOfflineBeforeTransfer(t *testing.T) {
	for _, change := range []string{"revoke", "field", "edit", "move", "replace", "cancel", "restart"} {
		t.Run(change, func(t *testing.T) {
			f, q, _ := setupModelPreview(t)
			a := f.a
			a.imeDemo = true
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			j := submitted(t, a, offlineDecision(t, a, q))
			var err error
			switch change {
			case "revoke", "field":
				grant := j.Approval
				if change == "field" {
					grant = q.Fields[1].Grant
				}
				_, err = a.Revoke(ctx, RevokeCommand{Decision: imeDecision(t, a), Grant: grant})
			case "edit":
				err = os.WriteFile(f.file, []byte(dictionaryNote+"外改"), 0600)
			case "move", "replace":
				err = os.Rename(f.file, f.file+".moved")
				if err == nil && change == "replace" {
					err = os.WriteFile(f.file, []byte(dictionaryNote), 0600)
				}
			case "cancel":
				cancel()
			case "restart":
				a.policy = policy.New(a.data)
			}
			if err != nil {
				t.Fatal(err)
			}
			a.transfer = func(model.Recipient, string, func(string) error) func(context.Context) model.Reply {
				t.Fatal("前置拒绝后仍接管")
				return nil
			}
			if err := a.runModels(ctx); err != nil && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			v := jobsPanel(t, a)
			if len(v.Jobs) != 1 || v.Usage.All.Count != 0 || v.Jobs[0].State == "waiting_review" {
				t.Fatal("未发却计入用量")
			}
			if _, err := a.ModelCandidates(t.Context(), ModelReview{Job: j.ID, Against: f.base}); err == nil {
				t.Fatal("拒绝后能查候选")
			}
		})
	}
}

// 用独立副本对照批准到期前一秒和截止时刻。排队后切换默认模型也不能续期。
func TestOfflineQueuedDeadline(t *testing.T) {
	for _, before := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			f, q, v := setupModelPreview(t)
			a := f.a
			a.imeDemo = true
			c := offlineDecision(t, a, q)
			j := submitted(t, a, c)
			set := modelChange()
			set.RequestKey, set.ExpectedRevision, set.Profiles.Global.Name = secondKey, 1, "other"
			if _, err := a.SetModelSettings(t.Context(), set); err != nil {
				t.Fatal(err)
			}
			var counts [2][2]int
			a.transfer = countOffline(t, v.Recipient, q, j, &counts)
			delay := time.Until(time.Unix(c.Ticket.Expires, 0))
			if before {
				delay -= time.Second
			}
			time.Sleep(delay)
			if err := a.runModels(t.Context()); err != nil {
				t.Fatal(err)
			}
			panel := jobsPanel(t, a)
			if len(panel.Jobs) != 1 || panel.Jobs[0].ID != j.ID || panel.Gap {
				t.Fatal("没有查回原任务")
			}
			if before {
				if counts != [2][2]int{{1, 1}, {0, 0}} || panel.Usage.All.Count != 1 || panel.Jobs[0].State != "waiting_review" {
					t.Fatal("截止前未按原批准交接")
				}
			} else if counts != [2][2]int{} || len(panel.Usage.Tasks) != 0 || panel.Jobs[0].State != "not_sent" {
				t.Fatal("到期时没有在登记和接管前停止")
			}
		})
	}
}
