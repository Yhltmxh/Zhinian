package local

import (
	"os"

	"golang.org/x/sys/windows"
)

func singleFile(f *os.File, fi os.FileInfo) bool {
	var info windows.ByHandleFileInformation
	return fi.Mode().IsRegular() && windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info) == nil &&
		info.NumberOfLinks == 1 && info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

// Windows 的同步边界是替换前对文件句柄的 FlushFileBuffers。目录句柄不支持同等的同步。
// 重启仍须核对两代，不能把进程强停测试等同于断电耐久性保证。
func syncDirectory(*os.Root) error { return nil }
