package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 停止或撤权已经落稳，独立清理尚未调度。此时不能先签收，等执行者去拦。
// 只撤派发仍可续验。放行清理后，原尝试已确认送达却无法取回才须另批风险。
func TestIsolatedRetryBeforeCleanup(t *testing.T) {
	for _, step := range []string{policy.Ask, policy.Understand} {
		for _, action := range []string{"stage", "cancel", "store", "read", "dispatch"} {
			t.Run(step+"/"+action, func(t *testing.T) {
				root := forceIsolatedStop(t, step, "received")
				ctx, data := t.Context(), filepath.Join(root, "data")
				s := &trialReplies{}
				a, wire, r := reopenTrialTurn(t, root, s)
				switch action {
				case "stage":
					revokeIME(t, a, policy.ResponseGrant(r.Job.Approval))
				case "store":
					revokeIME(t, a, r.Store)
				case "read":
					revokeIME(t, a, r.Read)
				case "dispatch":
					revokeIME(t, a, r.Job.Approval)
				case "cancel":
					c := ModelCancellation{Job: r.Job.ID, CancelCommand: CancelCommand{RequestKey: strings.Repeat("f", 32), All: true, ExpectedRevision: r.Job.Revision}}
					if _, err := a.CancelChat(ctx, c); err != nil {
						t.Fatal(err)
					}
				}
				enableTestKeys(t, a)
				id := startSession(t, a, "isolated")
				q, _ := stopSample(step)
				cmd, v := isolatedChatPreview(t, a, id, step, q)
				lost := action != "dispatch"
				if v.Pending != lost || v.Retry != "" {
					t.Error("清理前未按原会话和暂存许可核实")
				}
				if lost {
					if _, err := a.SubmitChat(ctx, cmd); err == nil {
						t.Error("失权回答待清理时仍能再次签收")
					}
				}
				if err := a.runChats(ctx); err != nil {
					t.Fatal(err)
				}
				a.checkResponses(ctx)
				checkCleared(t, data)
				_, v = isolatedChatPreview(t, a, id, step, q)
				if v.Pending || (v.Retry != "") != lost {
					t.Error("清理后重复风险与实际发布不符")
				}
				s.check(t, wire, 0)
			})
		}
	}
	for _, action := range []string{"stage", "dispatch"} {
		t.Run("dictionary.suggest/"+action, func(t *testing.T) {
			f := trialNoteCase(t, trialObject)
			ctx := t.Context()
			j, _ := f.receive(t)
			f.approveBeforeWrite(t, j)
			f.change(t, j, action)
			enableTestKeys(t, f.a)
			v, err := f.a.PreviewModel(ctx, f.selection)
			if err != nil || f.a.ConfirmDelivery(ctx, v) != nil {
				t.Fatal(err)
			}
			lost := action == "stage"
			if v.Pending != lost || v.Retry != "" || v.Existing != "" {
				t.Error("清理前换钥未按原许可核实")
			}
			if lost {
				cmd := f.preview(t)
				if _, err := f.a.SubmitModel(ctx, cmd); err == nil {
					t.Error("失权暂存清理前换钥可免确认风险签收")
				}
			}
			if err := f.a.runModels(ctx); err != nil {
				t.Fatal(err)
			}
			if lost {
				checkCleared(t, f.data)
				requireWordRetry(t, f.a, f.selection)
			}
			f.replies.check(t, f.wire, 1)
		})
	}
}
