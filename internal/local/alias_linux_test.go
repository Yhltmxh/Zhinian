package local

import (
	"os"
	"path/filepath"
	"testing"
)

func makeAlias(t *testing.T, dir, name, target string) {
	t.Helper()
	if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
}
