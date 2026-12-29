package local

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// 占位内容、设备、隐藏和系统项不属于本地发现范围。尤其不能为查看清单下载云端占位文件。
func excludedFile(info os.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	const omit = windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM | windows.FILE_ATTRIBUTE_DEVICE |
		windows.FILE_ATTRIBUTE_REPARSE_POINT | windows.FILE_ATTRIBUTE_OFFLINE | windows.FILE_ATTRIBUTE_RECALL_ON_OPEN | windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS
	return !ok || data.FileAttributes&omit != 0
}

func openListed(dir *os.Root, name string) (*os.File, error) {
	return dir.OpenFile(name, os.O_RDONLY|windows.O_FILE_FLAG_OPEN_REPARSE_POINT|windows.O_FILE_FLAG_OPEN_NO_RECALL, 0)
}
