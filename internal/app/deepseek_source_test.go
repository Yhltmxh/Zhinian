package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 每个交接点用一份独立副本，防止较早的撤权替较晚的复核挡住提交。
func TestIsolatedWordSourceBoundaries(t *testing.T) {
	for _, cut := range []string{"deliver", "result", "word", "export", "rollback"} {
		for _, change := range []string{"field", "edit"} {
			t.Run(cut+"/"+change, func(t *testing.T) {
				f := trialNoteCase(t, trialObject)
				a, ctx := f.a, t.Context()
				j, _ := f.receive(t)
				v := f.pending(t, j)
				if cut == "result" {
					f.change(t, j, change)
					if _, err := a.SaveIMEResult(ctx, IMEResultPermit{Decision: imeDecision(t, a), IMEInput: v.IMEInput, ID: v.ID}); err == nil {
						t.Fatal("原件变化或失权仍保存正式建议")
					}
					if ids, e := a.data.SnapshotIDs("results"); e != nil || len(ids) > 0 {
						t.Fatal("无权写入了候选")
					}
					if e := a.runModels(ctx); e != nil {
						t.Fatal(e)
					}
					checkCleared(t, f.data)
					return
				}
				v = f.authorize(t, v)
				if cut == "deliver" {
					f.change(t, j, change)
					if a.ConfirmDelivery(ctx, v) == nil {
						t.Fatal("交付时没有重查原件和读权")
					}
					if out, e := a.ModelCandidates(ctx, ModelReview{Job: j.ID, Against: f.base}); e == nil || len(out.Items) != 0 {
						t.Fatal("新请求仍能读到受限候选")
					}
					return
				}
				rows := handRows(openVersion(t, a, f.base).Rows)
				fixed := suggestedRow(t, v.Items[0], 2)
				fixed.Code = "chong qing yin hang"
				rows = append(rows, fixed)
				c := acceptRows(t, a, f.base, rows)
				if cut == "word" {
					f.change(t, j, change)
					if _, e := a.SaveIME(ctx, c); e == nil {
						t.Fatal("纠正后丢失来源限制")
					}
					if h, e := a.ListIME(ctx); e != nil || h.Revision != 1 {
						t.Fatal("无权新建了版本")
					}
					expectEmptyIME(t, f.target)
					return
				}
				commitRows(t, a, c)
				second := allowVersion(t, a, 2)
				actual := openVersion(t, a, second)
				if len(actual.Traces) != 1 || actual.Traces[0].Code == actual.Rows[1].Code {
					t.Fatal("人工修正未继承原建议")
				}
				cmp := IMECompare{From: f.base, To: second, Revision: 2}
				diff, e := a.CompareIME(ctx, cmp)
				if e != nil || len(diff.Changes.Added) != 1 || a.ConfirmDelivery(ctx, diff) != nil {
					t.Fatal("缺少可信比较", e)
				}
				_, publish := exportOffer(t, a, exportQuery(t, a, second, "first", ""))
				if cut == "export" {
					job := queueExport(t, a, publish)
					work, err := a.startIMEExport(ctx, job.ID)
					if err != nil {
						t.Fatal(err)
					}
					defer work.done()
					if e = work.stage(); e != nil {
						t.Fatal(e)
					}
					f.change(t, j, change)
					if e = work.publish(); e == nil {
						t.Fatal("交接前变化仍发布文件")
					}
					if _, e = os.Stat(filepath.Join(f.target, job.ID)); !errors.Is(e, os.ErrNotExist) {
						t.Fatal("出现未经批准的成品")
					}
					if e = a.settleIME(ctx, job.ID, ErrConflict); e != nil {
						t.Fatal(e)
					}
				} else {
					published := finishExport(t, a, publish)
					path := filepath.Join(f.target, published.ID)
					original := trialFiles(t, path)
					preview, back := exportOffer(t, a, exportQuery(t, a, f.base, "checked", published.ID))
					if preview.Changes == nil || len(preview.Changes.Removed) != 1 {
						t.Fatal("未揭示回退差异")
					}
					f.change(t, j, change)
					if a.ConfirmDelivery(ctx, preview) == nil {
						t.Fatal("旧回退预览未失效")
					}
					if _, e = a.SubmitIMEExport(ctx, back); e == nil {
						t.Fatal("仍可沿用旧成品回退")
					}
					if trialFiles(t, path) != original {
						t.Fatal("旧成品被改写")
					}
				}
				if a.ConfirmDelivery(ctx, diff) == nil || a.ConfirmDelivery(ctx, actual) == nil {
					t.Fatal("仍交付原差异或词表")
				}
				if v, e := a.OpenIME(ctx, second); e == nil || len(v.Rows)+len(v.Traces) > 0 {
					t.Fatal("受限版本仍可读")
				}
				if _, e := a.CompareIME(ctx, cmp); e == nil {
					t.Fatal("失权后仍可比较")
				}
				original := openVersion(t, a, f.base)
				rebuildIME(t, a, 2, f.base, original.Rows)
				clean := openVersion(t, a, allowVersion(t, a, 3))
				if len(clean.Traces) != 0 || len(clean.Rows) != 1 || clean.Rows[0].Text != "知年评估" {
					t.Fatal("旧版重建混入受限内容")
				}
				f.replies.check(t, f.wire, 1)
			})
		}
	}
}

func TestIsolatedWordApprovalRace(t *testing.T) {
	for _, compete := range []string{"save", "decline", "revoke"} {
		t.Run(compete, func(t *testing.T) {
			f := trialNoteCase(t, trialObject)
			j, _ := f.receive(t)
			v := f.pending(t, j)
			a, ctx := f.a, t.Context()
			cmd := IMEResultPermit{Decision: imeDecision(t, a), IMEInput: v.IMEInput, ID: v.ID}
			var ack, another policy.Receipt
			var ea, eb error
			var wg sync.WaitGroup
			start := make(chan struct{})
			wg.Go(func() { <-start; ack, ea = a.SaveIMEResult(ctx, cmd) })
			wg.Go(func() {
				<-start
				switch compete {
				case "save":
					another, eb = a.SaveIMEResult(ctx, cmd)
				case "decline":
					_, eb = a.CancelModel(ctx, ModelCancellation{Job: j.ID, CancelCommand: CancelCommand{RequestKey: strings.Repeat("d", 32), ExpectedRevision: j.Revision, All: true}})
				case "revoke":
					d := cmd.Decision
					d.RequestKey = strings.Repeat("f", 32)
					_, eb = a.Revoke(ctx, RevokeCommand{Decision: d, Grant: policy.ResponseGrant(j.Approval)})
				}
			})
			close(start)
			wg.Wait()
			if compete == "save" && (ea != nil || eb != nil || ack != another || ack.ID == "") || compete != "save" && (ea == nil) == (eb == nil) {
				t.Fatal("两页决定未按提交顺序生效", ea, eb)
			}
			if e := a.runModels(ctx); e != nil {
				t.Fatal(e)
			}
			ids, e := a.data.SnapshotIDs("results")
			if e != nil || len(ids) > 1 || (len(ids) == 1) != (ea == nil) {
				t.Fatal("结果数量不符")
			}
			checkCleared(t, f.data)
			f.replies.check(t, f.wire, 1)
		})
	}
}
