package local

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsActivationProtection(t *testing.T) {
	root := t.TempDir()
	d := own(t, root)
	defer release(t, d)
	i, err := d.Announce("127.0.0.1:54021")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := i.Close(); err != nil {
			t.Error(err)
		}
	}()
	raw, err := os.ReadFile(filepath.Join(root, "private", "run", contactName))
	if err != nil || len(raw) == 0 || bytes.Contains(raw, []byte(i.current.Key)) {
		t.Fatal("Windows 上不能持久化明文唤醒凭据")
	}
}
