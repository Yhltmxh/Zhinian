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

func TestSourcesRecreatedIdentity(t *testing.T) {
	// 空库被删除重建后，文件系统可能立刻复用设备号和 inode。旧决定不能跟过去。
	base := t.TempDir()
	seen := map[string]bool{}
	for range 24 {
		d := own(t, base)
		s, err := d.OpenSources("", true)
		if err != nil {
			release(t, d)
			t.Fatal(err)
		}
		id := s.Identity()
		release(t, d)
		if seen[id] {
			t.Fatal("新建资料库复用了旧身份")
		}
		seen[id] = true
		if err := os.Remove(filepath.Join(base, "sources")); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMovedLibrariesOverlap(t *testing.T) {
	dir := t.TempDir()
	d := own(t, t.TempDir())
	defer release(t, d)
	v, err := d.OpenVault(dir)
	if err != nil || v == nil {
		t.Fatal(err)
	}
	second := t.TempDir()
	if _, err := d.OpenSources(second, false); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(second, filepath.Join(dir, "other")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(second, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := d.OpenVault(""); err == nil {
		t.Fatal("资料库移入主库后没有停用")
	}
}
