package local

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestInventorySpecialNames(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"abc.MD", "ABC.md", "NUL.md", "nul .txt", "LPT¹.txt", "not:normal.md", "a.md ", "bad\\file.md", "bad\nfile", "bad\xffname", "ok.md"} {
		addFile(t, dir, name, originalText)
	}
	if err := os.Symlink("ok.md", filepath.Join(dir, "link.md")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "fifo.md"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := scanVault(t, dir).Inventory(t.Context())
	if err != nil || len(result.Files) != 1 || result.Files[0].Path() != "ok.md" || result.Skipped != 12 {
		t.Fatal("接受了跨平台有歧义的文件", len(result.Files), result.Skipped, err)
	}
}
