package local

import (
	"os"
	"unsafe"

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

// Windows 可跳过祖先目录的遍历检查。不能仅凭 private 限制过访问，就相信后来放入的子项。
func privateChild(f *os.File, fi os.FileInfo) bool {
	sd, err := windows.GetSecurityInfo(windows.Handle(f.Fd()), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false
	}
	owner, _, err := sd.Owner()
	if err != nil || !owner.Equals(user.User.Sid) {
		return false
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil || acl.AceCount != 1 {
		return false
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if windows.GetAce(acl, 0, &ace) != nil || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
		return false
	}
	// 同时检查继承标记，防止本目录安全而新建的文件落回默认权限。
	inherited := byte(windows.OBJECT_INHERIT_ACE | windows.CONTAINER_INHERIT_ACE)
	if ace.Header.AceFlags&(windows.INHERIT_ONLY_ACE|windows.NO_PROPAGATE_INHERIT_ACE) != 0 || fi.IsDir() && ace.Header.AceFlags&inherited != inherited {
		return false
	}
	return (*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(user.User.Sid)
}
