package local

import (
	"encoding/base64"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 仅限当前 Windows 用户，不指定整机范围。禁止弹窗或在保护失败时写明文。
func sealContact(key string) (string, error) {
	in := windows.DataBlob{Size: uint32(len(key)), Data: unsafe.StringData(key)}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return "", err
	}
	result := base64.StdEncoding.EncodeToString(unsafe.Slice(out.Data, out.Size))
	_, err := windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return result, err
}

// 仅解开当前用户的临时联络凭据。拒绝错误密文，复制后清除并释放系统缓冲区。
func unsealContact(value string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(b) == 0 {
		return "", errUnsafe
	}
	in := windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return "", errUnsafe
	}
	data := unsafe.Slice(out.Data, out.Size)
	key := string(data)
	clear(data)
	_, err = windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return key, err
}

// OpenBrowser 仅请 Windows 默认浏览器打开已验证的 IPv4 回环首页，不传入本地文件或凭据。
func OpenBrowser(host string) error {
	if !loopback(host) {
		return errUnsafe
	}
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	url, err := windows.UTF16PtrFromString("http://" + host + "/")
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, url, nil, nil, windows.SW_SHOWNORMAL)
}
