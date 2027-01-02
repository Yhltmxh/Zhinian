package app

import (
	"os"
	"path/filepath"
	"testing"
)

// 同一输入另批，服务可能返回完全一样的建议，也可能换序或变成空表。
// 移回原批次后，两次保存、阅读、暂缓和拒存仍须各自归属原任务。
func TestIsolatedRetrySeparatesBatches(t *testing.T) {
	for _, tc := range []struct {
		state, answer string
		size          int
	}{
		{"decline", trialObject, 2},
		{"same", trialObject, 2},
		{"empty", `{"candidates":[]}`, 0},
		{"reorder", `{"candidates":[{"ref":"s2","kind":"phrase","text":"PostgreSQL","code":"znpg"},{"ref":"s1","kind":"word","text":"重庆银行","code":"zhong qing yin xing"}]}`, 2},
	} {
		t.Run(tc.state, func(t *testing.T) {
			f := trialNoteCase(t, trialObject)
			a, ctx := f.a, t.Context()
			j, _ := f.receive(t)
			var first IMECandidates
			var path, parked string
			if tc.state == "decline" {
				f.approveBeforeWrite(t, j)
				f.change(t, j, "stage")
				if e := a.runModels(ctx); e != nil {
					t.Fatal(e)
				}
			} else {
				first = f.authorize(t, f.pending(t, j))
				if _, e := a.ReviewIME(ctx, reviewCmd(first, 2, "hold", "b")); e != nil {
					t.Fatal(e)
				}
				path = filepath.Join(f.data, "private", "results", "word-"+first.ID)
				parked = filepath.Join(f.data, "unavailable")
				if e := os.Rename(path, parked); e != nil {
					t.Fatal(e)
				}
			}
			f.replies.mu.Lock()
			f.replies.answers = append(f.replies.answers, tc.answer)
			f.replies.mu.Unlock()
			second := submitted(t, a, requireWordRetry(t, a, f.selection))
			if e := a.runModels(ctx); e != nil {
				t.Fatal(e)
			}
			f.replies.check(t, f.wire, 2)
			r, e := a.readModel(second.ID)
			if e != nil || r.Job.State != "waiting_review" {
				t.Fatal("另批的任务没有进入待审", e)
			}
			old, e := a.readModel(j.ID)
			if e != nil || r.Result != old.Result || j.ID == r.Job.ID {
				t.Fatal("原请求查重键或任务归属不正确", e)
			}
			q := ModelReview{Job: second.ID, Against: f.base}
			v, e := a.ModelCandidates(ctx, q)
			if e != nil || v.Saved || v.Read != "" || len(v.Items) != 0 || v.StagedUntil <= 0 || a.ConfirmDelivery(ctx, v) != nil {
				t.Fatal("新批准不能重开自己的暂存", e)
			}
			if v.Interrupted || v.ID == first.ID || old.WordRecord == r.WordRecord {
				t.Error("新回答继承了前一批的编号或保存决定")
			}
			if tc.state == "decline" {
				f.change(t, r.Job, "decline")
				if e := a.runModels(ctx); e != nil {
					t.Fatal(e)
				}
				checkClearedAttempts(t, f.data, 2)
				if _, e := a.ModelCandidates(ctx, q); e == nil {
					t.Fatal("拒存后仍能读取")
				}
				return
			}
			c := IMEResultPermit{Decision: imeDecision(t, a), ID: v.ID, IMEInput: v.IMEInput}
			saved, e := a.SaveIMEResult(ctx, c)
			if e != nil || saved.ID == first.Store {
				t.Fatal("新回答不能独立保存", e)
			}
			locked, e := a.ModelCandidates(ctx, q)
			if e != nil || !locked.Saved || locked.Store != saved.ID || locked.Read != "" || len(locked.Items) != 0 || a.ConfirmDelivery(ctx, locked) != nil {
				t.Fatal("旧读权覆盖了另批结果", e)
			}
			c.Decision = imeDecision(t, a)
			read, e := a.AllowIMEResult(ctx, c)
			if e != nil || read.ID == first.Read {
				t.Fatal("新回答不能另批阅读", e)
			}
			checkNew := func() {
				t.Helper()
				got, e := a.ModelCandidates(ctx, q)
				if e != nil || got.Task != second.ID || got.Read != read.ID || got.Revision != 0 || got.Items == nil || len(got.Items) != tc.size || a.ConfirmDelivery(ctx, got) != nil {
					t.Fatal("新批次的阅读或审阅沿用了先前的决定", e)
				}
				for _, item := range got.Items {
					if item.State != "pending" {
						t.Fatal("新候选被旧序号的决定改变")
					}
				}
			}
			checkNew()
			if _, e := os.Lstat(path); !os.IsNotExist(e) {
				t.Fatal("重试挤占了原批保存位置")
			}
			if e := os.Rename(parked, path); e != nil {
				t.Fatal(e)
			}
			checkNew()
			prior, e := a.ModelCandidates(ctx, ModelReview{Job: j.ID, Against: f.base})
			if e != nil || prior.Read != first.Read || prior.Store != first.Store || prior.Revision != 1 || len(prior.Items) != 2 || prior.Items[1].State != "held" || a.ConfirmDelivery(ctx, prior) != nil {
				t.Fatal("复原后丢失旧批权利或决定", e)
			}
			reuse := f.preview(t)
			if reuse.Dispatch || reuse.Retry != "" || reuse.Reuse != j.ID && reuse.Reuse != second.ID {
				t.Fatal("放回原批次后仍允许直接派发或未找到完整结果")
			}
			if reused, e := a.SubmitModel(ctx, reuse); e != nil || reused.ID != reuse.Reuse {
				t.Fatal("两批同时存在时复用了错误的任务", e)
			}
			checkClearedAttempts(t, f.data, 2)
			f.replies.check(t, f.wire, 2)
		})
	}
}
