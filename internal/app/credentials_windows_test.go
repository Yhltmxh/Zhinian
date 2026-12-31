package app

import (
	"context"
	"runtime"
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
			post.Call(dialog, 0x0111, 1, 0)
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
	closeApp(t, a)
	a = openApp(t, root)
	defer closeApp(t, a)
	v, err := a.ModelAccess(ctx)
	if err != nil || v.Keys.Dictionary.State != "missing" || v.Keys.Global.State != "protected" {
		t.Fatal("两种保存期限被混淆", err)
	}
	if _, err := model.ResolveDeepSeek(a.data, true, ""); err == nil {
		t.Fatal("专用缺钥时不能改用全局")
	}
	if _, err := model.ResolveDeepSeek(a.data, false, ""); err != nil {
		t.Fatal("无法核实全局引用", err)
	}
	removed, err := a.ChangeModelKey(ctx, KeyChange{Slot: "global", Action: "remove", Expected: v.Keys.Global.Version, Revision: 1})
	if err != nil || removed.Keys.Global.State != "missing" {
		t.Fatal("没有停用原凭据", err)
	}
	if calls, e := model.UsageReport(ctx, a.data); e != nil || len(calls.Tasks) != 0 {
		t.Fatal("凭据操作产生尝试", e)
	}
}
