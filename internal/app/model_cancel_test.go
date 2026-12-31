package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/model"
)

func TestOfflineCancelReceipt(t *testing.T) {
	for _, active := range []bool{true, false} {
		f, q, _ := setupModelPreview(t)
		a, ctx := f.a, t.Context()
		a.imeDemo = true
		j := submitted(t, a, offlineDecision(t, a, q))
		command := ModelCancellation{Job: j.ID, CancelCommand: CancelCommand{RequestKey: strings.Repeat("7", 32), All: true, ExpectedRevision: 1}}
		count := 0
		cancel := func() {
			before := jobsPanel(t, a)
			if err := a.ConfirmDelivery(ctx, before); err != nil {
				t.Fatal(err)
			}
			r, err := a.CancelModel(ctx, command)
			if err != nil || !r.Cancelled {
				t.Fatal("取消未落稳", err)
			}
			if err := a.ConfirmDelivery(ctx, before); !errors.Is(err, ErrConflict) {
				t.Fatal("取消后仍移交原任务清单", err)
			}
			if again, err := a.CancelModel(ctx, command); err != nil || r != again {
				t.Fatal("取消重交", err)
			}
			wrong := command
			wrong.RequestKey = strings.Repeat("9", 32)
			if _, err := a.CancelModel(ctx, wrong); !errors.Is(err, ErrConflict) {
				t.Fatal("接受过时的取消", err)
			}
		}
		if !active {
			cancel()
		}
		a.transfer = func(model.Recipient, string, func(string) error) func(context.Context) model.Reply {
			count++
			if !active {
				t.Fatal("排队中取消后仍派发")
			}
			return func(work context.Context) model.Reply {
				if _, err := a.CancelModel(ctx, command); !errors.Is(err, ErrConflict) {
					t.Fatal("旧修订取消在途任务", err)
				}
				command.ExpectedRevision = 2
				cancel()
				if work.Err() == nil {
					t.Fatal("等待未被中止")
				}
				return model.Reply{Finish: "timeout", Usage: `{"total_tokens":40}`}
			}
		}
		for range 2 {
			if err := a.runModels(ctx); err != nil {
				t.Fatal(err)
			}
		}
		v := jobsPanel(t, a)
		if !v.Jobs[0].Cancelled || active && (count != 1 || v.Jobs[0].State != "unknown" || v.Usage.All.Total.Known != "40") || !active && (count != 0 || v.Jobs[0].State != "cancelled" || v.Usage.All.Count != 0) {
			t.Fatal("取消后送达或用量错误", count)
		}
		if again, err := a.CancelModel(ctx, command); err != nil || again != v.Jobs[0] {
			t.Fatal("终态未查回取消回执", err)
		}
	}
}
