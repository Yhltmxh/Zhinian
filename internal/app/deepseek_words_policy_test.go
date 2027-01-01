package app

import (
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func (f noteTrial) change(t *testing.T, j ModelJob, action string) {
	t.Helper()
	switch action {
	case "dispatch":
		revokeIME(t, f.a, j.Approval)
	case "field":
		revokeIME(t, f.a, f.selection.Fields[1].Grant)
	case "directory":
		revokeIME(t, f.a, f.selection.Read)
	case "stage":
		revokeIME(t, f.a, policy.ResponseGrant(j.Approval))
	case "edit":
		if os.WriteFile(f.file, []byte(dictionaryNote+"外改合成正文"), 0600) != nil {
			t.Fatal("无法在交接之间外改合成原件")
		}
	case "key":
		keys, e := f.a.ModelAccess(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.a.ChangeModelKey(t.Context(), KeyChange{Revision: keys.Keys.Revision, Slot: "dictionary", Action: "memory", Expected: keys.Keys.Dictionary.Version}); e != nil {
			t.Fatal(e)
		}
	case "cancel", "decline":
		c := ModelCancellation{Job: j.ID, CancelCommand: CancelCommand{RequestKey: strings.Repeat("b", 32), ExpectedRevision: j.Revision, All: true}}
		other := c
		other.ExpectedRevision++
		if _, err := f.a.CancelModel(t.Context(), other); err == nil {
			t.Fatal("修订错误仍取消")
		}
		r, e := f.a.CancelModel(t.Context(), c)
		if e != nil || !r.Cancelled {
			t.Fatal("未记录停止或拒存决定", e)
		}
		if again, err := f.a.CancelModel(t.Context(), c); err != nil || again != r {
			t.Fatal("取消重放改变原决定", err)
		}
	}
}

func TestIsolatedWordNoHandoffAfterChange(t *testing.T) {
	for _, action := range []string{"field", "directory", "edit", "dispatch", "stage", "key", "cancel", "restart"} {
		t.Run(action, func(t *testing.T) {
			f := trialNoteCase(t, trialObject)
			j, _ := f.queue(t)
			f.change(t, j, action)
			if action == "restart" {
				f.a.Stop()
				f.a, _ = isolatedApp(t, f.a.data, f.replies)
				defer f.a.Stop()
			}
			for range 2 {
				if err := f.a.runModels(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			panel := jobsPanel(t, f.a)
			if panel.Gap || panel.Usage.All.Count != 0 || len(panel.Jobs) != 1 {
				t.Fatal("未发送却记为调用")
			}
			switch panel.Jobs[0].State {
			case "cancelled", "paused", "not_sent":
			default:
				t.Fatal("失效任务仍可派发", panel.Jobs[0].State)
			}
			f.replies.check(t, f.wire, 0)
			expectEmptyIME(t, f.target)
		})
	}
}

func TestIsolatedWordCleanupWhileWaiting(t *testing.T) {
	for _, action := range []string{"stage", "field", "directory", "edit", "decline", "expire"} {
		t.Run(action, func(t *testing.T) {
			f := trialNoteCase(t, trialObject)
			ctx, a := t.Context(), f.a
			job, submission := f.receive(t)
			v := f.pending(t, job)
			f.change(t, job, action)
			if action == "expire" {
				synctest.Test(t, func(t *testing.T) {
					time.Sleep(time.Until(time.Unix(submission.Ticket.Expires, 0)))
					if err := a.runModels(t.Context()); err != nil {
						t.Fatal(err)
					}
				})
			}
			if err := a.runModels(ctx); err != nil {
				t.Fatal(err)
			}
			checkCleared(t, f.data)
			if a.ConfirmDelivery(ctx, v) == nil {
				t.Fatal("仍能交付失效的一批")
			}
			if _, e := a.SaveIMEResult(ctx, IMEResultPermit{Decision: imeDecision(t, a), ID: v.ID, IMEInput: v.IMEInput}); e == nil {
				t.Fatal("无权仍写入正式结果")
			}
			if ids, e := a.data.SnapshotIDs("results"); e != nil || len(ids) != 0 {
				t.Fatal("拒绝后出现正式建议")
			}
			view := jobsPanel(t, a)
			want := map[string]string{"decline": "declined", "stage": "stage", "expire": "stage"}[action]
			if want == "" {
				want = "source"
			}
			if view.Gap || len(view.Jobs) != 1 || view.Jobs[0].State != "invalid" || view.Usage.All.Total.Known != "150" || view.Usage.Tasks[0].Reason != want {
				t.Fatal("暂存失效后没有说明结果与用量", view.Jobs[0].State)
			}
			if err := a.runModels(ctx); err != nil || jobsPanel(t, a).Jobs[0] != view.Jobs[0] {
				t.Fatal("再次接手重复处理")
			}
			if action == "decline" {
				cmd := f.preview(t)
				if cmd.Reuse != "" || cmd.Retry == "" || !cmd.Dispatch {
					t.Fatal("拒绝保存后未提示已送达风险")
				}
				cmd.Retry = ""
				if _, e := a.SubmitModel(ctx, cmd); e == nil {
					t.Fatal("绕过重复调用提示")
				}
			}
			f.replies.check(t, f.wire, 1)
		})
	}
}

func TestIsolatedWordObjectsAndDecisions(t *testing.T) {
	for _, tc := range []struct {
		name, answer string
		count        int
	}{
		{"empty", `{"candidates":[]}`, 0},
		{"blank", "  ", -1},
		{"unselected", strings.Replace(trialObject, "PostgreSQL", "内部样本", 1), -1},
		{"wrong", strings.Replace(trialObject, "s1", "s2", 1), -1},
		{"repeat", strings.Replace(trialObject, `"s1"`, `"s1","ref":"s1"`, 1), -1},
		{"extra", strings.Replace(trialObject, `"s1"`, `"s1","action":"save"`, 1), -1},
		{"code", strings.Replace(trialObject, "znpg", "Bad Code", 1), -1},
		{"array", exampleAnswer, -1},
		{"one", `{"candidates":[{"ref":"s1","kind":"phrase","text":"PostgreSQL","code":""}]}`, 1},
		{"duplicate", `{"candidates":[{"ref":"s1","kind":"word","text":"重庆银行","code":"chong qing yin hang"},{"ref":"s1","kind":"word","text":"重庆银行","code":"chong qing yin hang"}]}`, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := trialNoteCase(t, tc.answer)
			ctx, a := t.Context(), f.a
			if tc.name == "one" {
				f.selection.Fields = f.selection.Fields[1:]
			}
			j, _ := f.receive(t)
			q := ModelReview{Job: j.ID, Against: f.base}
			if tc.count < 0 {
				if j.State != "invalid" {
					t.Fatal("不合格回答未拒绝", j.State)
				}
				if v, err := a.ModelCandidates(ctx, q); err == nil || len(v.Items) > 0 {
					t.Fatal("不合格回答留下部分候选")
				}
				checkCleared(t, f.data)
				return
			}
			v := f.authorize(t, f.pending(t, j))
			if len(v.Items) != tc.count {
				t.Fatal("建议数不符")
			}
			if _, err := a.CancelModel(ctx, ModelCancellation{Job: j.ID, CancelCommand: CancelCommand{RequestKey: strings.Repeat("d", 32), ExpectedRevision: j.Revision, All: true}}); err == nil {
				t.Fatal("拒存破坏已保存的结果")
			}
			switch tc.name {
			case "one":
				if v.Items[0].Code != "" || v.Items[0].Ticket != "" || v.Items[0].Source != "PostgreSQL" {
					t.Fatal("未标明待补短码或标签出处")
				}
				for i, choice := range []string{"hold", "reject"} {
					c := reviewCmd(v, 1, choice, []string{"7", "8"}[i])
					if _, err := a.ReviewIME(ctx, c); err != nil {
						t.Fatal(err)
					}
					old := v
					var e error
					v, e = a.ModelCandidates(ctx, q)
					if e != nil || v.Items[0].State != []string{"held", "rejected"}[i] || a.ConfirmDelivery(ctx, old) == nil {
						t.Fatal("决定没有独立核对", e)
					}
				}
			case "duplicate":
				for _, it := range v.Items {
					if it.Ticket != "" || len(it.Relations) == 0 || it.Relations[0].Reason != "duplicate" {
						t.Fatal("重复词条仍可采用")
					}
				}
			}
			f.replies.check(t, f.wire, 1)
		})
	}
}

// 只交给传输层接收并暂存，先不执行词条校验。在这个间隙发生的决定由重启后的后台接手。
func TestIsolatedWordAfterReceipt(t *testing.T) {
	for _, action := range []string{"dispatch", "stage", "cancel", "field", "directory", "edit", "expire", "key"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			f := trialNoteCase(t, trialObject)
			a := f.a
			j, c := f.queue(t)
			r, err := a.readModel(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			r, err = a.saveModel(r, "running")
			if err != nil {
				t.Fatal(err)
			}
			a.inFlight = modelFlight{approval: j.Approval}
			wait, err := a.handoffModel(ctx, r)
			a.inFlight = modelFlight{}
			if err != nil {
				t.Fatal(err)
			}
			out, err := wait(ctx)
			if err != nil || out.State != "received" || !out.Staged {
				t.Fatal("未按本批许可暂存原回答", err)
			}
			f.change(t, r.Job, action)
			a.Stop()
			f.replies.check(t, f.wire, 1)
			next := &trialReplies{}
			f.a, f.wire = isolatedApp(t, a.data, next)
			defer f.a.Stop()
			if action == "expire" {
				synctest.Test(t, func(t *testing.T) {
					time.Sleep(time.Until(time.Unix(c.Ticket.Expires, 0)))
					if e := f.a.runModels(t.Context()); e != nil {
						t.Fatal(e)
					}
				})
			}
			for range 2 {
				if err := f.a.runModels(ctx); err != nil {
					t.Fatal(err)
				}
			}
			next.check(t, f.wire, 0)
			v := jobsPanel(t, f.a)
			if v.Gap || len(v.Jobs) != 1 || v.Usage.All.Count != 1 || v.Usage.All.Total.Known != "150" {
				t.Fatal("中断失去原尝试或重复核账")
			}
			if action == "dispatch" || action == "key" {
				f.pending(t, v.Jobs[0])
				return
			}
			checkCleared(t, f.data)
			want := map[string]string{"cancel": "declined", "stage": "stage", "expire": "stage"}[action]
			if want == "" {
				want = "source"
			}
			if v.Jobs[0].State != "invalid" || v.Usage.Tasks[0].Reason != want {
				t.Fatal("续验未说明终止原因", v.Jobs[0].State, v.Usage.Tasks[0].Reason)
			}
			if ids, e := f.a.data.SnapshotIDs("results"); e != nil || len(ids) > 0 {
				t.Fatal("失效回答进入正式结果")
			}
			expectEmptyIME(t, f.target)
		})
	}
}

func TestIsolatedWordCountRequiresRead(t *testing.T) {
	for _, tc := range []struct{ name, answer string }{
		{"empty", `{"candidates":[]}`}, {"two", trialObject},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := trialNoteCase(t, tc.answer)
			ctx, a := t.Context(), f.a
			j, _ := f.receive(t)
			v := f.pending(t, j)
			for _, state := range []string{"pending", "saved", "revoked"} {
				switch state {
				case "saved":
					if _, e := a.SaveIMEResult(ctx, IMEResultPermit{Decision: imeDecision(t, a), ID: v.ID, IMEInput: v.IMEInput}); e != nil {
						t.Fatal(e)
					}
				case "revoked":
					read, e := a.AllowIMEResult(ctx, IMEResultPermit{Decision: imeDecision(t, a), ID: v.ID, IMEInput: v.IMEInput})
					if e != nil {
						t.Fatal(e)
					}
					revokeIME(t, a, read.ID)
				}
				for _, n := range []int{1, 2, 3} {
					// 传入格式正确但不属于本批的许可，响应不能反映序号是否存在。
					c := reviewCmd(v, n, "hold", "b")
					c.Read = f.base.Read
					if _, err := a.ReviewIME(ctx, c); err != ErrDenied {
						t.Error("审阅在读权核对前暴露候选条数", state, n, err)
					}
					q := IMECandidateQuery{IMEInput: v.IMEInput, Against: f.base, Codes: make([]string, n)}
					if got, err := a.IMECandidates(ctx, q); err != nil || len(got.Items) != 0 {
						t.Error("未获准阅读时按编码数量区分候选", state, n, err)
					}
				}
			}
			if events, err := a.reviewLog(); err != nil || len(events) != 0 {
				t.Fatal("没有读权也保存了决定")
			}
			f.replies.check(t, f.wire, 1)
		})
	}
}
