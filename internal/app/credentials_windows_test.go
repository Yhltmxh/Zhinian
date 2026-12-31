package app

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/Yhltmxh/Zhinian/internal/model"
	"golang.org/x/sys/windows"
)

// 只在当前测试的锁定线程触发回调，不枚举桌面或检查其他进程的控件。
// 通过真实的应用入口验证本机窗口、槽选择和重启后的权限，不从工作台传递输入值。
func TestOrdinaryWindowsKeyDialog(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	api := windows.NewLazySystemDLL("user32.dll")
	timer := api.NewProc("SetTimer")
	kill := api.NewProc("KillTimer")
	active := api.NewProc("GetActiveWindow")
	item := api.NewProc("GetDlgItem")
	send := api.NewProc("SendMessageW")
	post := api.NewProc("PostMessageW")
	thread := windows.GetCurrentThreadId()
	// 操作只在当前线程的遮蔽编辑框已收到合成值时发生。
	var interrupt func() bool
	confirmed := 0
	tick := windows.NewCallback(func(_, _, id, _ uintptr) uintptr {
		if windows.GetCurrentThreadId() != thread {
			return 0
		}
		dialog, _, _ := active.Call()
		if dialog == 0 {
			return 0
		}
		edit, _, _ := item.Call(dialog, 100)
		if edit == 0 {
			return 0
		}
		masked, _, _ := send.Call(edit, 0xd2, 0, 0)
		if masked == 0 {
			return 0
		}
		kill.Call(0, id)
		fake, _ := windows.UTF16PtrFromString("ZHINIAN-OFFLINE-WINDOW-CHECK")
		ok, _, _ := send.Call(edit, 0x000c, 0, uintptr(unsafe.Pointer(fake)))
		runtime.KeepAlive(fake)
		if ok != 0 {
			confirmed++
			if interrupt == nil || interrupt() {
				post.Call(dialog, 0x0111, 1, 0)
			}
		}
		return 0
	})
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	a := openApp(t, root)
	if _, err := a.SetModelSettings(ctx, deepChange()); err != nil {
		t.Fatal(err)
	}
	for i, c := range []KeyChange{{Slot: "global", Revision: 1, Action: "protect"}, {Slot: "dictionary", Revision: 1, Action: "memory"}} {
		id, _, _ := timer.Call(0, 0, 50, tick)
		if id == 0 {
			t.Fatal("无法安排本线程的合成输入")
		}
		v, err := a.ChangeModelKey(ctx, c)
		kill.Call(0, id)
		if err != nil || confirmed != i+1 || v.Mode != "local" || v.Keys.Global.State != "protected" || i == 1 && v.Keys.Dictionary.State != "memory" {
			t.Fatal("本机遮蔽录入未完成", err)
		}
		ensureOmitted(t, v, "ZHINIAN-OFFLINE-", "Bearer")
	}
	before, err := a.ModelAccess(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i, cut := range []string{"cancel", "settings", "stop"} {
		work, stop := context.WithCancel(ctx)
		var updateErr error
		want := ErrKeyInput
		revision := uint64(1)
		if cut == "settings" {
			want = ErrConflict
		}
		if cut == "stop" {
			want, revision = ErrStopped, 2
		}
		interrupt = func() bool {
			switch cut {
			case "cancel":
				stop()
			case "stop":
				a.Stop()
			case "settings":
				change := deepChange()
				change.RequestKey, change.ExpectedRevision = strings.Repeat("f", 32), 1
				change.Profiles.Global.OutputTokens++
				_, updateErr = a.SetModelSettings(ctx, change)
				return true
			}
			// 不点击确定或关闭。必须由窗口自身的取消定时器结束等待。
			return false
		}
		id, _, _ := timer.Call(0, 0, 50, tick)
		if id == 0 {
			stop()
			t.Fatal("未安排中断")
		}
		_, e := a.ChangeModelKey(work, KeyChange{Slot: "global", Action: "protect", Revision: revision, Expected: before.Keys.Global.Version})
		kill.Call(0, id)
		stop()
		if ctx.Err() != nil || confirmed != i+3 || updateErr != nil || !errors.Is(e, want) || a.prompt != nil {
			t.Fatal("录入中断后错误提交或没有退出", cut, e, updateErr)
		}
		if state, e := model.KeyStatus(a.data); e != nil || state.Global != before.Keys.Global {
			t.Fatal("中断改变了槽", cut, e)
		}
	}
	interrupt = nil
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
