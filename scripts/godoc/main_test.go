package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocs(t *testing.T) {
	const valid = `// Package sample 供注释检查器验证分组、接口和字段。
package sample

const (
 // Done 只表示步骤执行完毕。
 Done = 1
 // Blocked 需用户决定。
 Blocked = 2
)

// View 只供查看。
type View struct{
 // ID 是后台任务标识。
 ID string
 hidden string
}

// Store 按任务读取。
type Store interface{
 // Read 仅在仍有权限时返回结果。
 Read() View
}

// Open 建立只读视图。
func Open() {}
`
	file := filepath.Join(t.TempDir(), "sample.go")
	for _, check := range []struct{ old, new, want string }{
		{"", "", ""},
		{"hidden string", "*Store", "Store"},
		{"hidden string", "// Store 提供按任务读取。\n *Store", ""},
		{"hidden string", "external.Remote[int]", "Remote"},
		{"// Package sample", "// sample", "Package sample"},
		{"// Done 只表示步骤执行完毕。", "", "Done"},
		{"// ID ", "// Name ", "ID"},
		{"// Read 仅在仍有权限时返回结果。", "", "Read"},
		{"func Open", "\nfunc Open", "Open"},
		{"// Open 建立只读视图。", "// Open", "Open"},
	} {
		if err := os.WriteFile(file, []byte(strings.Replace(valid, check.old, check.new, 1)), 0600); err != nil {
			t.Fatal(err)
		}
		found := issues([]string{file})
		if check.want == "" && len(found) > 0 || check.want != "" && (len(found) != 1 || !strings.Contains(found[0], check.want)) {
			t.Errorf("要定位 %q，实得 %v", check.want, found)
		}
	}
}
