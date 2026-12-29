package local

import (
	"os/exec"
	"testing"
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
