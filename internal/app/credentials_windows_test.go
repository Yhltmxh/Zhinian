package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/model"
)

// 从本机预览的表单入口核对合成槽与重启。取消、旧页面和停服都不能提交旧表单。
func TestOrdinaryWindowsKeyForm(t *testing.T) {
	const input = "ZHINIAN-OFFLINE-WINDOW-CHECK"
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	a := openApp(t, root)
	if _, err := a.SetModelSettings(ctx, deepChange()); err != nil {
		t.Fatal(err)
	}
	for i, c := range []KeyChange{{Slot: "global", Revision: 1, Action: "protect"}, {Slot: "dictionary", Revision: 1, Action: "memory"}} {
		v, err := a.EnterModelKey(ctx, c, input)
		if err != nil || v.Mode != "local" || v.Keys.Global.State != "protected" || i == 1 && v.Keys.Dictionary.State != "memory" {
			t.Fatal("本机表单录入未完成", err)
		}
		ensureOmitted(t, v, "ZHINIAN-OFFLINE-", "Bearer")
	}
	before, err := a.ModelAccess(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, cut := range []string{"cancel", "settings", "stop"} {
		work, stop := context.WithCancel(ctx)
		want := context.Canceled
		revision := uint64(1)
		switch cut {
		case "cancel":
			stop()
		case "stop":
			a.Stop()
			want, revision = ErrStopped, 2
		case "settings":
			change := deepChange()
			change.RequestKey, change.ExpectedRevision = strings.Repeat("f", 32), 1
			change.Profiles.Global.OutputTokens++
			if _, err := a.SetModelSettings(ctx, change); err != nil {
				stop()
				t.Fatal(err)
			}
			want = ErrConflict
		}
		_, e := a.EnterModelKey(work, KeyChange{Slot: "global", Action: "protect", Revision: revision, Expected: before.Keys.Global.Version}, input)
		stop()
		if ctx.Err() != nil || !errors.Is(e, want) {
			t.Fatal("过期或中断的表单未被拒绝", cut, e)
		}
		if state, e := model.KeyStatus(a.data); e != nil || state.Global != before.Keys.Global {
			t.Fatal("中断改变了槽", cut, e)
		}
	}
	closeApp(t, a)
	a = openApp(t, root)
	defer closeApp(t, a)
	v, err := a.ModelAccess(ctx)
	if err != nil || v.Keys.Dictionary.State != "missing" || v.Keys.Global.State != "protected" || v.Keys.Global != before.Keys.Global || v.Keys.Revision != 2 {
		t.Fatal("两种保存期限被混淆", err)
	}
	if _, err := model.ResolveDeepSeek(a.data, true, ""); err == nil {
		t.Fatal("专用缺钥时不能改用全局")
	}
	if _, err := model.ResolveDeepSeek(a.data, false, ""); err != nil {
		t.Fatal("无法核实全局引用", err)
	}
	removed, err := a.ChangeModelKey(ctx, KeyChange{Slot: "global", Action: "remove", Expected: v.Keys.Global.Version, Revision: 2})
	if err != nil || removed.Keys.Global.State != "missing" {
		t.Fatal("没有停用原凭据", err)
	}
	if calls, e := model.UsageReport(ctx, a.data); e != nil || len(calls.Tasks) != 0 {
		t.Fatal("凭据操作产生尝试", e)
	}
}
