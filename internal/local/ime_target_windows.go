package local

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// 不为核实目录触发云端取回，也不穿过目录联接。
func directoryRedirected(info os.FileInfo) bool {
	attr, ok := info.Sys().(*syscall.Win32FileAttributeData)
	const flags = windows.FILE_ATTRIBUTE_REPARSE_POINT | windows.FILE_ATTRIBUTE_OFFLINE | windows.FILE_ATTRIBUTE_RECALL_ON_OPEN | windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS
	return !ok || attr.FileAttributes&flags != 0
}
