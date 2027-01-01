package local

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	dialogAPI      = windows.NewLazySystemDLL("user32.dll")
	showKeyDialog  = dialogAPI.NewProc("DialogBoxIndirectParamW")
	endKeyDialog   = dialogAPI.NewProc("EndDialog")
	keyItem        = dialogAPI.NewProc("GetDlgItem")
	sendKeyMessage = dialogAPI.NewProc("SendMessageW")
	readKeyText    = dialogAPI.NewProc("GetDlgItemTextW")
	keyTimer       = dialogAPI.NewProc("SetTimer")
	keyCallback    = windows.NewCallback(keyDialogProc)
	// Win32 在打开对话框的线程同步回调。只登记当前调用，避免每次录入永久保留一个 Go 回调。
	activeDialogs sync.Map
)

type keyWindow struct {
	ctx     context.Context
	ready   func(uintptr)
	service bool
	input   KeyInput
}

// PromptKey 只在当前用户发起时打开本机合成凭据窗口。关闭或超时不提交任何内容。
func PromptKey(ctx context.Context, account string) (KeyInput, error) {
	return readKeyDialog(ctx, account, false, nil)
}

// PromptServiceKey 只从本机遮蔽窗口取得供官方服务使用的输入。取消、超时或格式不符均不得更新原槽。
func PromptServiceKey(ctx context.Context, account string) (KeyInput, error) {
	return readKeyDialog(ctx, account, true, nil)
}

func dialogMessage(edit, msg, w, l uintptr) uintptr {
	v, _, _ := sendKeyMessage.Call(edit, msg, w, l)
	return v
}

// 只对本次窗口的密码框读取一次。计时器随窗口销毁，页面离开或停服时结束模态等待。
func keyDialogProc(hwnd, msg, w, _ uintptr) uintptr {
	value, ok := activeDialogs.Load(windows.GetCurrentThreadId())
	if !ok {
		return 0
	}
	dialog := value.(*keyWindow)
	switch msg {
	case 0x0110: // WM_INITDIALOG。确认 ES_PASSWORD 真正生效后才允许用户输入。
		edit, _, _ := keyItem.Call(hwnd, 100)
		timer, _, _ := keyTimer.Call(hwnd, 1, 200, 0)
		if edit == 0 || timer == 0 || dialogMessage(edit, 0x00d2, 0, 0) == 0 {
			endKeyDialog.Call(hwnd, 3)
			return 1
		}
		// 多留一位让超长粘贴明确失败，避免把截短的认证值交给平台。
		dialogMessage(edit, 0x00c5, 121, 0)
		if dialog.ready != nil {
			// 原生隔离测试在窗口显示前使用同一控件，仍走正常的确认和读取路径。
			dialog.ready(edit)
			dialogMessage(hwnd, 0x0111, 1, 0)
		}
		return 1
	case 0x0113: // WM_TIMER
		if dialog.ctx.Err() != nil {
			endKeyDialog.Call(hwnd, 2)
		}
		return 1
	case 0x0010: // WM_CLOSE
		endKeyDialog.Call(hwnd, 2)
		return 1
	case 0x0111: // WM_COMMAND
		switch uint16(w) {
		case 1:
			var buf [128]uint16
			n, _, _ := readKeyText.Call(hwnd, 100, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
			input := windows.UTF16ToString(buf[:n])
			clear(buf[:])
			if !validKey(input, dialog.service) {
				endKeyDialog.Call(hwnd, 3)
				return 1
			}
			dialog.input = KeyInput{text: input}
			endKeyDialog.Call(hwnd, 1)
			return 1
		case 2:
			endKeyDialog.Call(hwnd, 2)
			return 1
		}
	}
	return 0
}

// DLGTEMPLATE 和每个子控件按 DWORD 对齐。使用系统 EDIT 的密码样式，不借用剪贴板、浏览器或凭据管理器。
func keyTemplate(account string, service bool) []uint16 {
	// WS_POPUP | WS_CAPTION | WS_SYSMENU | DS_MODALFRAME | DS_CENTER | DS_SETFONT
	data := []uint16{0x08c0, 0x80c8, 0, 0, 5, 0, 0, 282, 113, 0, 0}
	label := func(s string) { data = append(data, utf16.Encode([]rune(s))...); data = append(data, 0) }
	title, hint := "知年 · 本机离线验证", "只输入 ZHINIAN-OFFLINE- 开头的合成值，勿用真实密钥。"
	if service {
		title, hint = "知年 · DeepSeek 官方服务", "在此输入 API Key。录入不联网，发送前须逐次确认。"
	}
	label(title)
	data = append(data, 10)
	label("Microsoft YaHei UI")
	item := func(style uint32, x, y, width, height, id, class uint16, text string) {
		if len(data)%2 != 0 {
			data = append(data, 0)
		}
		data = append(data, uint16(style), uint16(style>>16)|0x5000, 0, 0, x, y, width, height, id, 0xffff, class)
		label(text)
		data = append(data, 0)
	}
	item(0, 10, 8, 262, 24, 101, 0x82, "DeepSeek · "+account)
	item(0, 10, 34, 262, 18, 102, 0x82, hint)
	item(0x008100a0, 10, 54, 262, 17, 100, 0x81, "")
	item(0x10001, 134, 83, 66, 20, 1, 0x80, "确认录入")
	item(0x10000, 206, 83, 66, 20, 2, 0x80, "取消")
	return data
}

func readKeyDialog(ctx context.Context, account string, service bool, ready func(uintptr)) (KeyInput, error) {
	if err := ctx.Err(); err != nil {
		return KeyInput{}, err
	}
	data := keyTemplate(account, service)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	thread := windows.GetCurrentThreadId()
	dialog := &keyWindow{ctx: ctx, service: service, ready: ready}
	activeDialogs.Store(thread, dialog)
	defer activeDialogs.Delete(thread)
	result, _, _ := showKeyDialog.Call(0, uintptr(unsafe.Pointer(&data[0])), 0, keyCallback, 0)
	runtime.KeepAlive(data)
	if ctx.Err() != nil || result == 2 {
		return KeyInput{}, context.Canceled
	}
	if result != 1 || dialog.input.text == "" {
		return KeyInput{}, errors.New("未取得凭据，请核对本机窗口和输入格式")
	}
	return dialog.input, nil
}
