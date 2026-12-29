package local

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestBackupSealFixesFileAndChecksAttributes(t *testing.T) {
	for _, attr := range []uint32{windows.FILE_ATTRIBUTE_HIDDEN, windows.FILE_ATTRIBUTE_READONLY, windows.FILE_ATTRIBUTE_SYSTEM} {
		root := t.TempDir()
		b := targetForTest(t, root)
		f := stageSample(t, b, "B"+strings.Repeat("c", 64))
		p := f.Stamp()
		if _, err := f.Seal(t.Context()); err != nil {
			t.Fatal(err)
		}
		name := filepath.Join(root, backupArea, p.temporary())
		if err := os.Rename(name, name+".old"); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Error("复核后未固定暂存名字", err)
			if err == nil {
				if err := os.Rename(name+".old", name); err != nil {
					t.Fatal(err)
				}
			}
		}
		ptr, err := windows.UTF16PtrFromString(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := windows.SetFileAttributes(ptr, attr); err == nil {
			if err := f.Publish(t.Context()); err == nil {
				t.Error("发布了属性变化的文件", attr)
			}
			if _, err := os.Stat(filepath.Join(root, backupArea, p.final())); !errors.Is(err, os.ErrNotExist) {
				t.Error("留下错误正式文件", err)
			}
		} else if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func rejectedBackupMove(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
}
