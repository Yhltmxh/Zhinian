package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func preparedReview(t *testing.T, a *App, q IMECandidateQuery) IMECandidates {
	t.Helper()
	ctx := t.Context()
	v, err := a.IMECandidates(ctx, q)
	if err != nil || v.Saved || v.Read != "" || v.Store != "" || len(v.Items) == 0 {
		t.Fatal("必须先预览", err)
	}
	c := IMEResultPermit{Decision: imeDecision(t, a), IMEInput: q.IMEInput, ID: v.ID}
	if _, err := a.AllowIMEResult(ctx, c); err == nil {
		t.Fatal("允许在结果落盘前批准阅读")
	}
	fake := c
	fake.ID = strings.Repeat("1", 64)
	if _, err := a.SaveIMEResult(ctx, fake); err == nil {
		t.Fatal("伪造候选批号")
	}
	saved, err := a.SaveIMEResult(ctx, c)
	if err != nil || saved.Revoked {
		t.Fatal("原建议保存失败", err)
	}
	if r, err := a.SaveIMEResult(ctx, c); err != nil || r != saved {
		t.Fatal("重交保存没有原回执", err)
	}
	if a.ConfirmDelivery(ctx, v) == nil {
		t.Fatal("仍交付保存前的旧预览")
	}
	locked, err := a.IMECandidates(ctx, q)
	if err != nil || !locked.Saved || locked.Read != "" || locked.Store != saved.ID || len(locked.Items) != 0 || a.ConfirmDelivery(ctx, locked) != nil {
		t.Fatal("未独立核对结果阅读许可", err)
	}
	ensureOmitted(t, locked, "重庆", "PostgreSQL", "znpg")
	c.Decision = imeDecision(t, a)
	read, err := a.AllowIMEResult(ctx, c)
	if err != nil || read.ID == saved.ID {
		t.Fatal("独立阅读失败", err)
	}
	if r, err := a.AllowIMEResult(ctx, c); err != nil || r != read {
		t.Fatal("丢失读权回执", err)
	}
	current, err := a.IMECandidates(ctx, q)
	if err != nil || current.ID != v.ID || current.Store != saved.ID || current.Read != read.ID || current.Revision != 0 || len(current.Items) != len(v.Items) || current.Items[0].State != "pending" || a.ConfirmDelivery(ctx, current) != nil {
		t.Fatal("不能复用已保存建议", err)
	}
	return current
}

func reviewCmd(v IMECandidates, item int, action string, key string) IMEReview {
	return IMEReview{IMEInput: v.IMEInput, ID: v.ID, Store: v.Store, Read: v.Read, Revision: v.Revision, Item: item, Choice: action, RequestKey: strings.Repeat(key, 32)}
}

func TestIMEReviewDecisions(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	a.imeDemo = true
	q := sampleChoice(f.choose(t), f.base)
	v := preparedReview(t, a, q)
	hold := reviewCmd(v, 2, "hold", "a")
	for _, edit := range []func(*IMEReview){
		func(c *IMEReview) { c.Item = 3 },
		func(c *IMEReview) { c.Read = v.Store },
		func(c *IMEReview) { c.Choice = "adopt" },
		func(c *IMEReview) { c.ID = strings.Repeat("3", 64) },
		func(c *IMEReview) { c.Revision++ },
	} {
		bad := hold
		edit(&bad)
		if _, err := a.ReviewIME(ctx, bad); err == nil {
			t.Fatal("无效决定生效")
		}
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			ack, err := a.ReviewIME(ctx, hold)
			if err != nil || ack.Revision != 1 || ack.RequestKey != hold.RequestKey {
				t.Error("双击没有相同决定", err)
			}
		})
	}
	wg.Wait()
	if a.ConfirmDelivery(ctx, v) == nil {
		t.Fatal("暂缓后仍交付旧审阅")
	}
	for _, key := range []string{"a", "b"} {
		if _, err := a.ReviewIME(ctx, reviewCmd(v, 2, "reject", key)); !errors.Is(err, ErrConflict) {
			t.Fatal("同键异参或两页旧修订未冲突", err)
		}
	}
	q.Codes = []string{"zhong qing yin hang", "zncs"}
	held, err := a.IMECandidates(ctx, q)
	if err != nil || held.Revision != 1 || held.Items[1].State != "held" || held.Items[0].State != "pending" || held.Items[0].Original != "chong qing yin hang" {
		t.Fatal("改码丢弃暂缓决定或覆盖原建议", err)
	}
	if _, err := a.ReviewIME(ctx, reviewCmd(held, 2, "reject", "b")); err != nil {
		t.Fatal(err)
	}
	q.Codes = nil
	rejected, err := a.IMECandidates(ctx, q)
	if err != nil || rejected.Revision != 2 || rejected.Items[1].State != "rejected" || rejected.Items[1].Code != "znpg" {
		t.Fatal("重开后复活拒绝项", err)
	}
	if _, err := a.ReviewIME(ctx, reviewCmd(rejected, 2, "resume", "c")); err != nil {
		t.Fatal(err)
	}
	current, err := a.IMECandidates(ctx, q)
	if err != nil || current.Revision != 3 || current.Items[1].State != "pending" {
		t.Fatal("不能明确恢复", err)
	}
	revokeIME(t, a, current.Store)
	if ack, err := a.ReviewIME(ctx, hold); err != nil || ack.Revision != 1 {
		t.Error("仍有读权应能查回原决定", err)
	}
	if _, err := a.ReviewIME(ctx, reviewCmd(current, 2, "hold", "d")); err == nil {
		t.Fatal("撤销后仍写决定")
	}
	revokeIME(t, a, current.Read)
	if a.ConfirmDelivery(ctx, current) == nil {
		t.Fatal("撤权交付旧结果")
	}
	locked, err := a.IMECandidates(ctx, q)
	if err != nil || !locked.Saved || locked.Read != "" || len(locked.Items) != 0 {
		t.Fatal("撤权后重新生成建议", err)
	}
	if h, err := a.ListIME(ctx); err != nil || h.Revision != 1 {
		t.Fatal("审阅生成新版", err)
	}
	expectEmptyIME(t, f.target)
}

func TestIMEReviewSource(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	pick := localChoice(f.choose(t), f.base)
	v := preparedReview(t, a, pick)
	if err := os.WriteFile(f.file, []byte(dictionaryNote+"更改正文"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ReviewIME(ctx, reviewCmd(v, 1, "reject", "a")); err == nil || a.ConfirmDelivery(ctx, v) == nil {
		t.Fatal("没有复核原件")
	}
}

func TestIMEReviewNeverResurrects(t *testing.T) {
	for _, kind := range []string{"缺结果", "丢审阅", "重授保存", "换用途"} {
		t.Run(kind, func(t *testing.T) {
			f := noteFixture(t)
			a, ctx := f.a, t.Context()
			q := localChoice(f.choose(t), f.base)
			start := imeDecision(t, a)
			v := preparedReview(t, a, q)
			stale := reviewCmd(v, 1, "hold", "b")
			if kind == "重授保存" {
				revokeIME(t, a, v.Store)
				if _, err := a.SaveIMEResult(ctx, IMEResultPermit{IMEInput: q.IMEInput, Decision: imeDecision(t, a), ID: v.ID}); err != nil {
					t.Fatal(err)
				}
				if _, err := a.ReviewIME(ctx, stale); err == nil {
					t.Fatal("重授复活旧决定")
				}
				return
			}
			if kind == "换用途" {
				revokeIME(t, a, q.Selection.Fields[0].Grant)
				grant, err := a.AllowIMEField(ctx, IMEFieldPermit{Decision: imeDecision(t, a), IMENote: q.Selection.IMENote, Field: q.Selection.Fields[0].ID})
				if err != nil {
					t.Fatal(err)
				}
				q.Selection.Fields[0].Grant = grant.ID
				if _, err := a.SaveIMEResult(ctx, IMEResultPermit{IMEInput: q.IMEInput, Decision: start, ID: v.ID}); !errors.Is(err, ErrConflict) {
					t.Fatal("换用途后同键未冲突", err)
				}
				if reused, err := a.IMECandidates(ctx, q); err != nil || reused.ID != v.ID || !reused.Saved {
					t.Fatal("新授权不能复用相同结果", err)
				}
				return
			}
			if _, err := a.ReviewIME(ctx, reviewCmd(v, 1, "reject", "a")); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(f.data, "private", "ime-reviews", "choices")
			if kind == "缺结果" {
				revokeIME(t, a, v.Read)
				dir = filepath.Join(f.data, "private", "results", "word-"+v.ID)
			}
			if err := os.Rename(dir, filepath.Join(f.data, "detached")); err != nil {
				t.Fatal(err)
			}
			if revived, err := a.IMECandidates(ctx, q); err == nil && len(revived.Items) != 0 {
				t.Fatal("结果失权或审阅丢失，仍显示原建议")
			}
			if _, err := a.ReviewIME(ctx, stale); err == nil {
				t.Fatal("已拒绝后重复启用旧决定")
			}
			if kind == "缺结果" {
				partial, err := a.IMECandidates(ctx, q)
				if err != nil || !partial.Interrupted {
					t.Fatal("未区分未提交结果", err)
				}
				permit := IMEResultPermit{IMEInput: q.IMEInput, Decision: start, ID: v.ID}
				if _, err := a.SaveIMEResult(ctx, permit); err == nil {
					t.Fatal("旧键自动补写")
				}
				permit.Decision = imeDecision(t, a)
				if _, err := a.SaveIMEResult(ctx, permit); err != nil {
					t.Fatal("明确恢复失败", err)
				}
				if locked, err := a.IMECandidates(ctx, q); err != nil || !locked.Saved || len(locked.Items) != 0 || locked.Read != "" {
					t.Fatal("恢复带回读权", err)
				}
				permit.Decision = imeDecision(t, a)
				if _, err := a.AllowIMEResult(ctx, permit); err != nil {
					t.Fatal(err)
				}
				if recovered, err := a.IMECandidates(ctx, q); err != nil || len(recovered.Items) != 1 || recovered.Items[0].State != "rejected" {
					t.Fatal("恢复丢失原决定", err)
				}
			}
		})
	}
}

func TestIMEResultDoubleClick(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	q := localChoice(f.choose(t), f.base)
	v, err := a.IMECandidates(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	for _, decide := range []func(context.Context, IMEResultPermit) (policy.Receipt, error){a.SaveIMEResult, a.AllowIMEResult} {
		c := IMEResultPermit{Decision: imeDecision(t, a), IMEInput: q.IMEInput, ID: v.ID}
		var wg sync.WaitGroup
		var receipts [4]policy.Receipt
		for i := range receipts {
			wg.Go(func() {
				r, err := decide(ctx, c)
				if err != nil {
					t.Error("重交未获原回执", err)
				}
				receipts[i] = r
			})
		}
		wg.Wait()
		for _, r := range receipts {
			if r != receipts[0] || r.Revision != c.ExpectedRevision+1 {
				t.Fatal("同一决定没有相同回执")
			}
		}
	}
}

func TestIMEResultConcurrentPermit(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	q := localChoice(f.choose(t), f.base)
	for _, action := range []policy.Action{policy.Store, policy.Read} {
		// 两个点击已经在同一修订完成原件定位，第二个排在任务锁外。
		first, err := a.pickBatch(ctx, q.IMEInput)
		if err != nil {
			t.Fatal(err)
		}
		second, err := a.pickBatch(ctx, q.IMEInput)
		if err != nil {
			first.source.Close()
			t.Fatal(err)
		}
		c := IMEResultPermit{Decision: imeDecision(t, a), IMEInput: q.IMEInput, ID: first.batch.Key}
		r, one := a.commitResult(ctx, c, action, first)
		first.source.Close()
		// 另一个点击刚取得旧修订，第一次已在字段复核前提交。
		if late, err := a.batchAt(ctx, second.source, second.status, c.IMEInput); err != nil {
			t.Error("核对过程中同键请求完成，应仍可查回", err)
		} else if got, err := a.commitResult(ctx, c, action, late); err != nil || got != r {
			t.Error("迟到重交没有原回执", err)
		}
		again, two := a.commitResult(ctx, c, action, second)
		second.source.Close()
		if one != nil || two != nil || again != r {
			t.Fatal("排队的同键重交没有返回相同回执", one, two)
		}
	}
}

func TestIMEReviewInterruptedMark(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	q := localChoice(f.choose(t), f.base)
	v := preparedReview(t, a, q)
	first := reviewCmd(v, 1, "hold", "c")
	if _, err := a.ReviewIME(ctx, first); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.data, "private", "identity", "ime-reviews")
	if err := os.Rename(dir, filepath.Join(f.data, "mark-one")); err != nil {
		t.Fatal(err)
	}
	if r, err := a.ReviewIME(ctx, first); err != nil || r.Revision != 1 {
		t.Fatal("未核对领先一代的决定", err)
	}
	held, err := a.IMECandidates(ctx, q)
	if err != nil || held.Revision != 1 {
		t.Fatal(err)
	}
	if _, err := a.ReviewIME(ctx, reviewCmd(held, 1, "reject", "e")); err != nil {
		t.Fatal("未补齐标记", err)
	}
	if snap, err := a.data.ReadSnapshot("identity", "ime-reviews"); err != nil || snap.Revision != 2 {
		t.Fatal("没有推进到新修订", err)
	}
}

func TestIMEFieldDoubleClick(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	fields, err := a.IMENoteFields(ctx, f.note)
	if err != nil {
		t.Fatal(err)
	}
	c := IMEFieldPermit{Decision: imeDecision(t, a), IMENote: f.note, Field: fields.Fields[0].ID}
	var wg sync.WaitGroup
	var receipts [4]policy.Receipt
	for i := range receipts {
		wg.Go(func() {
			r, err := a.AllowIMEField(ctx, c)
			if err != nil {
				t.Error("重复点击未查回字段许可", err)
			}
			receipts[i] = r
		})
	}
	wg.Wait()
	for _, r := range receipts {
		if r != receipts[0] || r.Revision != c.ExpectedRevision+1 {
			t.Fatal("相同字段批准未获得唯一回执")
		}
	}
}
