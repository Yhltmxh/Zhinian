package local

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 直接在已占用的父目录句柄下排他创建。返回的就是新目录，不在创建后凭名字另认暂存。
func createIMEStage(target *libraryRoot, name string) (*os.File, error) {
	sd, err := privateACL()
	if err != nil {
		return nil, err
	}
	part, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return nil, err
	}
	obj := windows.OBJECT_ATTRIBUTES{RootDirectory: windows.Handle(target.handle.Fd()), ObjectName: part, Attributes: windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE, SecurityDescriptor: sd}
	obj.Length = uint32(unsafe.Sizeof(obj))
	var h windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&h, windows.GENERIC_READ|windows.SYNCHRONIZE, &obj, &status, nil, windows.FILE_ATTRIBUTE_NORMAL, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, windows.FILE_CREATE, windows.FILE_DIRECTORY_FILE|windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_OPEN_REPARSE_POINT, 0, 0)
	runtime.KeepAlive(target.handle)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), filepath.Join(target.path, name)), nil
}

func guardIMEOutput(dir *os.Root, name string, size int64, expected Baseline, use imeUse) (*os.File, error) {
	var change uint32
	if use != inspectIME {
		change = windows.WRITE_DAC
	}
	if use == discardIME {
		change |= windows.DELETE
	}
	return lockVersion(dir, name, size, expected, change, windows.FILE_SHARE_READ)
}

// 暂存必须属于本次签收。对同一句柄执行改名或移除空目录，不用路径找替代件。
func imeStageHandle(target *libraryRoot, p IMEStamp, access uint32) (*os.File, error) {
	path := `\\?\` + filepath.Join(target.path, p.temporary())
	full, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(full, windows.GENERIC_READ|windows.DELETE|access, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_OPEN_NO_RECALL, 0)
	if err != nil {
		return nil, err
	}
	dir := os.NewFile(uintptr(h), path)
	fi, statErr := dir.Stat()
	key, keyErr := fileIdentity(dir)
	actual, pathErr := normalizedName(h)
	if statErr != nil || keyErr != nil || pathErr != nil || !fi.IsDir() || excludedFile(fi) || actual != path || !key.sameMount(target.key) || key.id() != p.Directory || !privateAccess(dir, fi) {
		return nil, errors.Join(errUnsafe, statErr, keyErr, pathErr, dir.Close())
	}
	return dir, nil
}

// NTFS 不允许仍有子文件打开时改名。仅在新建且已经核实的三个句柄上暂时限制为本人只读，
// 杜绝关闭到改名之间的普通改写、移走和混入。不递归设置权限，不改变用户指定目录的权限。
func imeHandoffACL() (*windows.SECURITY_DESCRIPTOR, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return windows.SecurityDescriptorFromString("D:P(A;;FRFX;;;" + user.User.Sid.String() + ")")
}

func applyIMEDACL(file *os.File, acl *windows.SECURITY_DESCRIPTOR) error {
	err := windows.SetKernelObjectSecurity(windows.Handle(file.Fd()), windows.DACL_SECURITY_INFORMATION, acl)
	runtime.KeepAlive(file)
	return err
}

// 仅在刚才封住的原件上恢复私有权限。交接期间又有人改过权限时，保留对方的决定。
func imeSealed(file *os.File) bool {
	sd, err := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	runtime.KeepAlive(file)
	if err != nil {
		return false
	}
	who, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false
	}
	owner, _, err := sd.Owner()
	if err != nil || !owner.Equals(who.User.Sid) {
		return false
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil || acl.AceCount != 1 {
		return false
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	return windows.GetAce(acl, 0, &ace) == nil && ace.Header.AceType == windows.ACCESS_ALLOWED_ACE_TYPE && ace.Header.AceFlags == 0 &&
		ace.Mask == windows.FILE_GENERIC_READ|windows.FILE_GENERIC_EXECUTE && (*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(owner)
}

// 关闭后通过完整身份、范围与数据流再次核对。before 非空才在原件上恢复本次收紧前的权限。
func checkSealedIMEFile(dir, name string, id IMEFile, before *windows.SECURITY_DESCRIPTOR) (err error) {
	path := `\\?\` + filepath.Join(dir, name)
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(ptr, windows.GENERIC_READ|windows.WRITE_DAC, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_OPEN_NO_RECALL, 0)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(h), path)
	defer func() { err = errors.Join(err, file.Close()) }()
	fi, statErr := file.Stat()
	key, keyErr := fileIdentity(file)
	actual, pathErr := normalizedName(h)
	if statErr != nil || keyErr != nil || pathErr != nil || actual != path || key.id() != id.File || fi.Size() != id.Size || !singleFile(file, fi) || excludedFile(fi) || !imeStreams(file, false) || !imeSealed(file) {
		return errUnsafe
	}
	b, err := io.ReadAll(io.LimitReader(file, id.Size+1))
	if err != nil || int64(len(b)) != id.Size || digest(b) != id.Digest {
		return errUnsafe
	}
	if before == nil {
		return nil
	}
	return applyIMEDACL(file, before)
}

func markIMERemoved(file *os.File) error {
	remove := byte(1)
	err := windows.SetFileInformationByHandle(windows.Handle(file.Fd()), windows.FileDispositionInfo, &remove, 1)
	runtime.KeepAlive(file)
	return err
}

// 发布和撤回均先封住本批目录，按同一组已核准句柄复查，才允许做最后的改名或删除。
func (t *IMETarget) finishIMEDirectory(ctx context.Context, space IMESpace, p IMEStamp, pair *imePair, use imeUse) (err error) {
	target := t.dir
	var info struct {
		replace byte
		root    windows.Handle
		length  uint32
		name    [66]uint16
	}
	name, err := windows.UTF16FromString(p.Operation)
	if err != nil || len(name) != len(info.name) {
		return errors.Join(errUnsafe, err)
	}
	copy(info.name[:], name)
	info.length = uint32((len(name) - 1) * 2)
	hold, err := imeHandoffACL()
	if err != nil {
		return err
	}
	stage, err := imeStageHandle(target, p, windows.WRITE_DAC)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, stage.Close()) }()
	path := filepath.Join(target.path, p.temporary())
	var removed [3]bool
	for i, file := range []*os.File{stage, pair.dict, pair.table} {
		if !imeStreams(file, i == 0) || i != 0 && !imeOriginalFile(file) {
			return errUnsafe
		}
		prev, e := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if e != nil {
			return e
		}
		if e = applyIMEDACL(file, hold); e != nil {
			return e
		}
		defer func() {
			if removed[i] {
				return
			}
			if i == 0 || pair.dict != nil {
				if !imeSealed(file) {
					err = errors.Join(err, errUnsafe)
					return
				}
				err = errors.Join(err, applyIMEDACL(file, prev))
				return
			}
			if i == 1 {
				err = errors.Join(err, checkSealedIMEFile(path, imeDictionary, p.Dictionary, prev))
			} else {
				err = errors.Join(err, checkSealedIMEFile(path, imeTable, p.Table, prev))
			}
		}()
	}
	// 目录现已拒绝新增、删除及改名。沿原句柄再数一次，第三项绝不能随两表交付。
	names, err := stage.Readdirnames(3)
	if err != nil || len(names) != 2 || !(names[0] == imeDictionary && names[1] == imeTable || names[0] == imeTable && names[1] == imeDictionary) {
		return errors.Join(errUnsafe, err)
	}
	if !imeStreams(stage, true) || !imeStreams(pair.dict, false) || !imeStreams(pair.table, false) {
		return errUnsafe
	}
	if use == discardIME {
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = t.checkBeforeMove(space, &p.IMEFolder, stage); err != nil {
			return err
		}
		// 三个原件都确认完才能标记第一份。标记本身即可能在任一关闭路径生效。
		if !imeSealed(stage) || !imeStreams(stage, true) {
			return errUnsafe
		}
		for _, file := range []*os.File{pair.dict, pair.table} {
			fi, e := file.Stat()
			if e != nil || !singleFile(file, fi) || !imeSealed(file) || !imeStreams(file, false) {
				return errUnsafe
			}
		}
		for i, file := range []*os.File{pair.dict, pair.table} {
			if err = markIMERemoved(file); err != nil {
				return err
			}
			removed[i+1] = true
		}
		if err = pair.closeFiles(); err != nil {
			return err
		}
		err = markIMERemoved(stage)
		removed[0] = err == nil
		return err
	}
	var status windows.IO_STATUS_BLOCK
	h := windows.Handle(stage.Fd())
	if err = pair.closeFiles(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = t.checkBeforeMove(space, &p.IMEFolder, stage); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = t.checkReceipts(ctx, space); err != nil {
		return err
	}
	if !imeSealed(stage) {
		return errUnsafe
	}
	if err = checkSealedIMEFile(path, imeDictionary, p.Dictionary, nil); err != nil {
		return err
	}
	if err = checkSealedIMEFile(path, imeTable, p.Table, nil); err != nil {
		return err
	}
	// 同级单名，替换标志与目标根均保持为零。
	err = windows.NtSetInformationFile(h, &status, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), windows.FileRenameInformation)
	if err == nil {
		path = filepath.Join(target.path, p.Operation)
	}
	return err
}

// NTFS 的具名数据流不在目录项或默认内容摘要中。目录必须没有数据流，
// 普通文件只允许默认的 ::$DATA。缓冲区装不下或无法枚举均按不明处理。
func imeStreams(file *os.File, directory bool) bool {
	var stream struct {
		next      uint32
		length    uint32
		size      int64
		allocated int64
		name      [32]uint16
	}
	err := windows.GetFileInformationByHandleEx(windows.Handle(file.Fd()), windows.FileStreamInfo, (*byte)(unsafe.Pointer(&stream)), uint32(unsafe.Sizeof(stream)))
	runtime.KeepAlive(file)
	if directory {
		return errors.Is(err, windows.ERROR_HANDLE_EOF) || err == nil && stream.next == 0 && stream.length == 0
	}
	return err == nil && stream.next == 0 && stream.length == 14 && windows.UTF16ToString(stream.name[:7]) == "::$DATA"
}

// 私有目录新建的文件应仍是本人独享的完整访问权，手动收紧也不能擅自放开。
func imeOriginalFile(file *os.File) bool {
	sd, err := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	runtime.KeepAlive(file)
	if err != nil {
		return false
	}
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED != 0 {
		return false
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil || acl.AceCount != 1 {
		return false
	}
	const full = 0x1f01ff
	var ace *windows.ACCESS_ALLOWED_ACE
	return windows.GetAce(acl, 0, &ace) == nil && ace.Mask == full
}
