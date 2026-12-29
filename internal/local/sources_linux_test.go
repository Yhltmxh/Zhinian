package local

import (
	"os"
	"path/filepath"
	"testing"
)

// Linux 允许移动仍打开的目录。资料库被替换，或本来在库外的私有区被移进库，都必须停写。
func TestSourcesLostBoundary(t *testing.T) {
	for _, source := range []bool{true, false} {
		t.Run(map[bool]string{true: "替换库", false: "私有区移入库"}[source], func(t *testing.T) {
			dir := t.TempDir()
			d := own(t, dir)
			defer release(t, d)
			s, err := d.OpenSources("", true)
			if err != nil {
				t.Fatal(err)
			}
			from, to := "private", "sources/other"
			if source {
				from, to = "sources", "moved"
			}
			if err := os.Rename(filepath.Join(dir, from), filepath.Join(dir, to)); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(dir, from), 0700); err != nil {
				t.Fatal(err)
			}
			if err := s.verify(); err == nil {
				t.Fatal("目录移位后依然可写")
			}
		})
	}
}

// 只核最后一级身份无法发现祖先移位后留下的转向链接。
func TestSourcesAncestorMoved(t *testing.T) {
	for _, move := range []string{"data", "library"} {
		t.Run(move, func(t *testing.T) {
			base := t.TempDir()
			d := own(t, filepath.Join(base, "data", "root"))
			defer release(t, d)
			library := filepath.Join(base, "library", "root")
			if err := os.MkdirAll(library, 0700); err != nil {
				t.Fatal(err)
			}
			s, err := d.OpenSources(library, false)
			if err != nil {
				t.Fatal(err)
			}
			from := filepath.Join(base, move)
			to := filepath.Join(library, "other")
			if move == "library" {
				to = filepath.Join(base, "data", "root", "private", "other")
			}
			if err := os.Rename(from, to); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(to, from); err != nil {
				t.Fatal(err)
			}
			if err := s.verify(); err == nil {
				t.Error("祖先移位后仍认为资料库与私有区相互独立")
			}
			if move == "data" {
				if _, err := d.SaveSnapshot("policy", "local", 0, []byte("{}")); err == nil {
					t.Error("向已被移入库内的私有区写入")
				}
			}
		})
	}
}
