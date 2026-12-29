package local

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func makeAlias(t *testing.T, dir, name, target string) {
	t.Helper()
	// NTFS 目录联接不要求开发者模式。参数都是测试内的固定名称。
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", name, target)
	cmd.Dir = dir
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
}

func TestVolumeDecision(t *testing.T) {
	// 没有改动卷配置。用句柄查询的返回形状验证最终卷的拒绝分支。
	for _, item := range [][2]string{
		{`\\?\C:\local`, "exFAT"},
		{`\\?\UNC\invalid\share`, "NTFS"},
		{`\\?\Volume{unknown}\path`, "NTFS"},
		{`C:\local`, "NTFS"},
	} {
		if _, err := fixedNTFS(item[0], item[1]); err == nil {
			t.Fatal("误放行非目标卷")
		}
	}
}

func TestWindowsLongHandleName(t *testing.T) {
	root, err := resolveDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rel := strings.Repeat(strings.Repeat("A", 176)+"/", 3) + "ReadMe.md"
	file := addFile(t, root, rel, originalText)
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	name, err := normalizedName(windows.Handle(f.Fd()))
	if err != nil || name != `\\?\`+file {
		t.Fatal("长路径的句柄位置被截断或改变", err)
	}
}

func directoryACL(t *testing.T, path string) *windows.SECURITY_DESCRIPTOR {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal("权限查询失败")
	}
	return sd
}

func recordPermissions(t *testing.T, path string) func() {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	// 额外授予 LocalSystem 只读，确保存在非当前用户的访问项。
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + user.User.Sid.String() + ")(A;OICI;FR;;;SY)")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
	if err != nil {
		t.Fatal(err)
	}
	before := directoryACL(t, path).String()
	return func() {
		if before == "" || before != directoryACL(t, path).String() {
			t.Fatal("拒绝时改动了原有权限")
		}
	}
}

func checkNewPermissions(t *testing.T, path string) {
	t.Helper()
	sd := directoryACL(t, path)
	ctl, _, err := sd.Control()
	if err != nil || ctl&windows.SE_DACL_PROTECTED == 0 {
		t.Fatal("不能继承父目录权限")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	owner, _, err := sd.Owner()
	if err != nil || !owner.Equals(user.User.Sid) {
		t.Fatal("非当前用户所有")
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil || acl.AceCount != 1 {
		t.Fatal("应仅有一个访问项")
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if windows.GetAce(acl, 0, &ace) != nil || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE ||
		ace.Header.AceFlags != windows.OBJECT_INHERIT_ACE|windows.CONTAINER_INHERIT_ACE ||
		!(*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(user.User.Sid) {
		t.Fatal("私有区没有限制到当前用户")
	}
}

func TestPrivateHandleExcludesRename(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "private")
	parent := testRoot(t, dir)
	if err := makePrivate(parent, "private"); err != nil {
		t.Fatal(err)
	}
	f, err := openDirectory(parent, "private")
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "renamed")
	conflict := os.Rename(path, target)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(conflict, windows.ERROR_SHARING_VIOLATION) && !errors.Is(conflict, windows.ERROR_ACCESS_DENIED) {
		t.Fatal("校验期间目录仍可被替换", conflict)
	}
	if err := os.Rename(path, target); err != nil {
		t.Fatal("释放后无法改名", err)
	}
}

func TestDataDriveRelative(t *testing.T) {
	dir := t.TempDir()
	child := filepath.Join(dir, "here")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(child)
	if d, err := OpenData(filepath.VolumeName(dir) + `..\wrong`); err == nil {
		release(t, d)
		t.Fatal("接受了相对当前盘的上级跳转")
	}
	if _, err := os.Lstat(filepath.Join(dir, "wrong")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("已在其他位置创建目录")
	}
}

func TestWorkspaceLockDirectoryInsideSecondLibrary(t *testing.T) {
	vault, sources := t.TempDir(), t.TempDir()
	t.Setenv("LOCALAPPDATA", sources)
	if data, err := OpenWorkspace(t.TempDir(), vault, sources); err == nil {
		release(t, data)
		t.Fatal("没有拒绝将运行锁放入资料库")
	}
	if items, err := os.ReadDir(sources); err != nil || len(items) != 0 {
		t.Fatal("第一次挂载就在第二个库内创建了运行文件")
	}
}

func TestWindowsLocksOutsideDefaultLibraries(t *testing.T) {
	for _, lib := range []string{"vault", "sources"} {
		t.Run(lib, func(t *testing.T) {
			data := t.TempDir()
			base := filepath.Join(data, lib)
			if err := os.Mkdir(base, 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("LOCALAPPDATA", base)
			d := own(t, data)
			defer release(t, d)
			var err error
			if lib == "vault" {
				_, err = d.OpenSources(t.TempDir(), false)
			} else {
				_, err = d.OpenVault(t.TempDir())
			}
			if err == nil {
				t.Error("未检查另一默认库中的锁目录")
			}
			if items, err := os.ReadDir(base); err != nil || len(items) != 0 {
				t.Fatal("默认库出现运行目录")
			}
		})
	}
}

func TestWindowsLockLeafReserved(t *testing.T) {
	base := t.TempDir()
	t.Setenv("LOCALAPPDATA", base)
	root := t.TempDir()
	first := own(t, t.TempDir())
	vault, err := first.OpenVault(root)
	if err != nil {
		release(t, first)
		t.Fatal(err)
	}
	leaf := filepath.Join(base, "ZhinianLibraryLocks", vault.Identity())
	if duplicate, err := OpenData(leaf); !errors.Is(err, ErrLibrary) {
		if duplicate != nil {
			release(t, duplicate)
		}
		t.Error("占用中的库锁目录可被误认为重复启动的数据根", err)
	}
	release(t, first)
	// 旧运行目录丢失锁文件、仍保留叶目录时，不能在别的用途已占用的目录中重建锁。
	if err := os.Remove(filepath.Join(leaf, leaseName)); err != nil {
		t.Fatal(err)
	}
	data := own(t, leaf)
	defer release(t, data)
	again := own(t, t.TempDir())
	defer release(t, again)
	if _, err := again.OpenVault(root); !errors.Is(err, ErrLibrary) {
		t.Error("未在打开专用锁前识别已有数据根", err)
	}
}
