package app

import (
	"errors"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func modelDecision(t *testing.T, a *App, q IMEMaterials, v ModelPreview) ModelApproval {
	t.Helper()
	d := imeDecision(t, a)
	d.ExpectedIdentity, d.ExpectedRevision = v.Head.Identity, v.Head.Revision
	return ModelApproval{Decision: d, Selection: q, Scope: v.Scope, Ticket: v.Ticket, Simulation: true}
}

func TestModelApprovalReviewAndRevoke(t *testing.T) {
	f, q, v := setupModelPreview(t)
	ctx, a := t.Context(), f.a
	c := modelDecision(t, a, q, v)
	// 主库保护表原本就登记文件名。批准和撤销期间必须逐字节保持不变。
	previous := map[string]string{}
	ids, err := a.data.SnapshotIDs("library")
	if err != nil || len(ids) == 0 {
		t.Fatal("缺少原件保护记录", err)
	}
	for _, id := range ids {
		snapshot, err := a.data.ReadSnapshot("library", id)
		if err != nil {
			t.Fatal(err)
		}
		previous[id] = string(snapshot.Body)
	}
	if v.Approved != "" || c.Ticket.Expires == 0 || !digestID.MatchString(c.Ticket.Seal) {
		t.Fatal("预览未带核对期限或默认批准")
	}
	bad := v
	bad.Ticket.Expires++
	if a.ConfirmDelivery(ctx, bad) == nil {
		t.Fatal("篡改期限仍交付")
	}
	r, err := a.ApproveModel(ctx, c)
	if err != nil || r.Revision != v.Head.Revision+1 || r.Revoked || r.Current != r.Revision {
		t.Fatal("批准未生效", err)
	}
	if a.ConfirmDelivery(ctx, v) == nil {
		t.Fatal("批准后仍交付旧预览")
	}
	after, err := a.PreviewModel(ctx, q)
	if err != nil || after.Approved != r.ID || after.Scope != c.Scope || a.ConfirmDelivery(ctx, after) != nil {
		t.Fatal("核对不到同一演示决定", err)
	}
	if _, err := a.ApproveModel(ctx, modelDecision(t, a, q, after)); !errors.Is(err, ErrConflict) {
		t.Fatal("重复授予同范围", err)
	}
	if again, err := a.ApproveModel(ctx, c); err != nil || again != r {
		t.Fatal("丢响应后重复批准", err)
	}
	stale := RevokeCommand{Decision: c.Decision, Grant: r.ID}
	stale.RequestKey = secondKey
	if _, err := a.Revoke(ctx, stale); !errors.Is(err, ErrConflict) {
		t.Fatal("旧修订撤销", err)
	}
	revoke := RevokeCommand{Decision: imeDecision(t, a), Grant: r.ID}
	wrong := revoke
	wrong.ExpectedIdentity = strings.Repeat("3", 64)
	if _, err := a.Revoke(ctx, wrong); !errors.Is(err, ErrConflict) {
		t.Fatal("同修订错身份可撤销", err)
	}
	removed, err := a.Revoke(ctx, revoke)
	if err != nil || removed.Revision != r.Revision+1 {
		t.Fatal("无法独立撤销", err)
	}
	if again, err := a.Revoke(ctx, revoke); err != nil || again != removed {
		t.Fatal("重复撤销", err)
	}
	if old, err := a.ApproveModel(ctx, c); err != nil || !old.Revoked || old.Current != removed.Current {
		t.Fatal("原键恢复失效许可", err)
	}
	staleApproval := c
	staleApproval.Decision = imeDecision(t, a)
	if _, err := a.ApproveModel(ctx, staleApproval); err == nil {
		t.Fatal("换新键和修订复活旧批准")
	}
	if latest, err := a.PreviewModel(ctx, q); err != nil || latest.Approved != "" {
		t.Fatal("撤销影响了本地阅读或恢复原批准", err)
	}
	for _, area := range []string{"policy", "settings", "library"} {
		ids, err := a.data.SnapshotIDs(area)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range ids {
			snap, err := a.data.ReadSnapshot(area, id)
			if err != nil {
				t.Fatal(err)
			}
			if area == "library" {
				if previous[id] != string(snap.Body) {
					t.Fatal("模拟决定改变了保护表")
				}
				delete(previous, id)
			} else {
				ensureOmitted(t, string(snap.Body), "合成编号")
			}
			ensureOmitted(t, string(snap.Body), "重庆银行", "PostgreSQL", "内部样本", "正文", "znpg", "ZHINIAN-OFFLINE-", c.Ticket.Seal, v.Template.Instruction)
			if area == "policy" {
				ensureOmitted(t, string(snap.Body), v.Recipient.Profile.Endpoint, v.Recipient.Profile.Account)
			}
		}
	}
	if len(previous) > 0 {
		t.Fatal("模拟决定删除了保护记录")
	}
	checkModelEffects(t, f)
}

func TestModelApprovalRefusesSubstitution(t *testing.T) {
	f, q, v := setupModelPreview(t)
	a, ctx := f.a, t.Context()
	c := modelDecision(t, a, q, v)
	other := q
	other.Fields = q.Fields[:1]
	one, err := a.PreviewModel(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	for _, edit := range []func(*ModelApproval){
		func(x *ModelApproval) { x.Selection = other; x.Scope = one.Scope },
		func(x *ModelApproval) { x.Selection = other }, func(x *ModelApproval) { x.Ticket = one.Ticket },
		func(x *ModelApproval) { x.Scope = one.Scope }, func(x *ModelApproval) { x.Ticket.Expires += 60 },
		func(x *ModelApproval) { x.Ticket.Seal = strings.Repeat("e", 64) }, func(x *ModelApproval) { x.ExpectedRevision-- },
		func(x *ModelApproval) { x.ExpectedIdentity = strings.Repeat("e", 64) }, func(x *ModelApproval) { x.Simulation = false },
		func(x *ModelApproval) { x.RequestKey = "" },
	} {
		bad := c
		edit(&bad)
		if r, err := a.ApproveModel(ctx, bad); err == nil || r.ID != "" {
			t.Fatal("篡改后批准")
		}
	}
	change := modelChange()
	for i, edit := range []func(*ModelChange){
		func(c *ModelChange) { c.Profiles.Global.OutputTokens = 1024 },
		func(c *ModelChange) { c.Profiles.Global.Endpoint = "https://else.invalid/v1" },
		func(c *ModelChange) { c.Profiles.Global = modelChange().Profiles.Global },
	} {
		edit(&change)
		change.RequestKey = strings.Repeat(string(rune('d'+i)), 32)
		change.ExpectedRevision = uint64(i + 1)
		if _, err := a.SetModelSettings(ctx, change); err != nil {
			t.Fatal(err)
		}
		newView, err := a.PreviewModel(ctx, q)
		if err != nil || newView.Scope == c.Scope {
			t.Fatal("改设置未改变范围", err)
		}
		if _, err := a.ApproveModel(ctx, c); err == nil {
			t.Fatal("对不同选项套用旧批准")
		}
		forged := c
		forged.Scope = newView.Scope
		if _, err := a.ApproveModel(ctx, forged); err == nil {
			t.Fatal("对新配置重算摘要仍批准")
		}
		c = modelDecision(t, a, q, newView)
	}
	if h, err := a.policy.Head(); err != nil || h != v.Head {
		t.Fatal("拒绝路径改变许可")
	}
	checkModelEffects(t, f)
}

func TestModelApprovalChangedSource(t *testing.T) {
	for _, cause := range []string{"edit", "revoke", "directory"} {
		t.Run(cause, func(t *testing.T) {
			f, q, v := setupModelPreview(t)
			a, ctx := f.a, t.Context()
			c := modelDecision(t, a, q, v)
			switch cause {
			case "edit":
				if err := os.WriteFile(f.file, []byte(dictionaryNote+"变化"), 0600); err != nil {
					t.Fatal(err)
				}
			case "revoke":
				revokeIME(t, a, q.Fields[0].Grant)
			case "directory":
				revokeIME(t, a, q.Read)
			}
			before, err := a.policy.Head()
			if err != nil {
				t.Fatal(err)
			}
			if r, err := a.ApproveModel(ctx, c); err == nil || r.ID != "" {
				t.Fatal("原件失效后批准")
			}
			if after, err := a.policy.Head(); err != nil || before != after {
				t.Fatal("拒绝路径写了批准")
			}
		})
	}
}

func TestModelApprovalConcurrent(t *testing.T) {
	f, q, v := setupModelPreview(t)
	a, ctx := f.a, t.Context()
	c := modelDecision(t, a, q, v)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 4 {
		wg.Go(func() {
			<-start
			if r, err := a.ApproveModel(ctx, c); err != nil || r.Revision != v.Head.Revision+1 {
				t.Error("同一决定并发时不能查回", err)
			}
		})
	}
	close(start)
	wg.Wait()
	c.RequestKey = secondKey
	if _, err := a.ApproveModel(ctx, c); !errors.Is(err, ErrConflict) {
		t.Fatal("第二页用旧修订批准", err)
	}
	if now, err := a.policy.Head(); err != nil || now.Revision != v.Head.Revision+1 {
		t.Fatal("同批重复批准")
	}
}

func TestModelApprovalRestartReceipt(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data, target, vault := t.TempDir(), t.TempDir(), t.TempDir()
	ctx := t.Context()
	var c ModelApproval
	var saved policy.Receipt
	func() {
		a := openExportApp(t, data, target)
		defer closeApp(t, a)
		defer a.Stop()
		f := attachDictionaryNote(t, a, data, target, vault, dictionaryNote)
		q := f.choose(t)
		if _, err := a.SetModelSettings(ctx, modelChange()); err != nil {
			t.Fatal(err)
		}
		preview, err := a.PreviewModel(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		c = modelDecision(t, a, q, preview)
		saved, err = a.ApproveModel(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
	}()
	a := openExportApp(t, data, target)
	defer closeApp(t, a)
	defer a.Stop()
	if _, err := a.data.OpenVault(vault); err != nil {
		t.Fatal(err)
	}
	if r, err := a.ApproveModel(ctx, c); err != nil || r != saved {
		t.Fatal("重启后不能复核原回执", err)
	}
	v, err := a.PreviewModel(ctx, c.Selection)
	if err != nil || v.Recorded != saved.ID || v.Approved != "" {
		t.Fatal("重启后未确认原模拟决定", err)
	}
	if state, err := a.Permissions(); err != nil || state.Head.Revision != saved.Current {
		t.Fatal("记录回执时不能额外生成决定")
	}
	revokeIME(t, a, saved.ID)
	if r, err := a.ApproveModel(ctx, c); err != nil || !r.Revoked || r.Current != saved.Current+1 {
		t.Fatal("重启后撤销失效", err)
	}
}

func TestApprovalReceiptAfterSettingsChange(t *testing.T) {
	f, q, v := setupModelPreview(t)
	a, ctx := f.a, t.Context()
	c := modelDecision(t, a, q, v)
	approved, err := a.ApproveModel(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	change := modelChange()
	change.ExpectedRevision, change.RequestKey = 1, secondKey
	change.Profiles.Global.OutputTokens++
	if _, err := a.SetModelSettings(ctx, change); err != nil {
		t.Fatal(err)
	}
	current, err := a.PreviewModel(ctx, q)
	if err != nil || current.Approved != "" || current.Scope == v.Scope {
		t.Fatal("改选项后继承旧批准", err)
	}
	if got, err := a.ApproveModel(ctx, c); err != nil || got != approved {
		t.Fatal("仅改设置导致原键无法核账", err)
	}
	bad := c
	bad.Scope = current.Scope
	if _, err := a.ApproveModel(ctx, bad); !errors.Is(err, ErrConflict) {
		t.Fatal("换范围仍可查回", err)
	}
	bad = c
	bad.Selection.Fields = bad.Selection.Fields[:1]
	if _, err := a.ApproveModel(ctx, bad); !errors.Is(err, ErrConflict) {
		t.Fatal("换选择仍可查回", err)
	}
	if _, err := a.Revoke(ctx, RevokeCommand{Decision: imeDecision(t, a), Grant: approved.ID}); err != nil {
		t.Fatal(err)
	}
	if r, err := a.ApproveModel(ctx, c); err != nil || !r.Revoked || r.Current != approved.Current+1 {
		t.Fatal("查询撤销状态失败", err)
	}
	revokeIME(t, a, q.Fields[0].Grant)
	if _, err := a.ApproveModel(ctx, c); err == nil {
		t.Fatal("已无材料用途仍提供回执")
	}
}

func TestApprovalReceiptWhenSettingsUnavailable(t *testing.T) {
	f, q, v := setupModelPreview(t)
	a, ctx := f.a, t.Context()
	c := modelDecision(t, a, q, v)
	once, err := a.ApproveModel(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.data.SaveSnapshot("settings", "models", 1, []byte(`{"schema":2}`)); err != nil {
		t.Fatal(err)
	}
	if got, err := a.ApproveModel(ctx, c); err != nil || got != once {
		t.Fatal("配置损坏时应能按原键查回", err)
	}
	c.Decision = imeDecision(t, a)
	if _, err := a.ApproveModel(ctx, c); !errors.Is(err, ErrStorage) {
		t.Fatal("设置不可靠仍接受新批准", err)
	}
	if got, err := a.PreviewModel(ctx, q); !errors.Is(err, ErrStorage) || len(got.Fields) != 0 {
		t.Fatal("设置损坏仍得到原文", err)
	}
}
