package local

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestVaultAliasExclusion(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	shared := filepath.Join(tmp, "shared")
	if err := os.Mkdir(shared, 0700); err != nil {
		t.Fatal(err)
	}
	makeAlias(t, tmp, "alias", "shared")
	alias := filepath.Join(tmp, "alias")
	first := own(t, filepath.Join(tmp, "data"))
	second := own(t, filepath.Join(tmp, "other"))
	defer release(t, second)
	v, err := first.OpenVault(alias)
	if err != nil || len(v.Identity()) != 64 {
		release(t, first)
		t.Fatal("未挂载已选主库", err)
	}
	for _, path := range []string{shared, alias} {
		if _, err := second.OpenVault(path); !errors.Is(err, ErrInUse) {
			t.Error("通过别名重复挂载主库", err)
		}
		if _, err := second.OpenSources(path, false); !errors.Is(err, ErrInUse) {
			t.Error("把占用中的主库改作另一实例的资料库", err)
		}
	}
	release(t, first)
	after, err := second.OpenVault(shared)
	if err != nil || after.Identity() != v.Identity() {
		t.Fatal("原数据根释放后未能按同一身份接管", err)
	}
	if files, err := os.ReadDir(shared); err != nil || len(files) != 0 {
		t.Error("主库内出现运行文件")
	}
}

func TestSeparateLibraries(t *testing.T) {
	base := t.TempDir()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	parent := filepath.Join(base, "external")
	child := filepath.Join(parent, "nested")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	makeAlias(t, base, "alias", "external")
	alias := filepath.Join(base, "alias")
	for _, pair := range [][2]string{{parent, alias}, {alias, child}, {child, alias}} {
		for _, sourcesFirst := range []bool{true, false} {
			d := own(t, t.TempDir())
			var first, second error
			if sourcesFirst {
				_, first = d.OpenSources(pair[1], false)
				_, second = d.OpenVault(pair[0])
			} else {
				_, first = d.OpenVault(pair[0])
				_, second = d.OpenSources(pair[1], false)
			}
			release(t, d)
			if first != nil || second == nil {
				t.Fatal("重叠库未被第二次打开阻止", first, second)
			}
		}
	}
}

func TestVaultDefaultAndBinding(t *testing.T) {
	base := t.TempDir()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data := filepath.Join(base, "data")
	d := own(t, data)
	defer release(t, d)
	missing := filepath.Join(base, "missing")
	for _, path := range []string{"", missing, base, data, filepath.Join(data, "private")} {
		if _, err := d.OpenVault(path); err == nil {
			t.Fatal("主库接管了重叠目录或主动补建")
		}
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("补建了还没获准的主库")
	}
	if _, err := d.OpenSources("", true); err != nil {
		t.Fatal(err)
	}
	makeAlias(t, data, "vault", "sources")
	if _, err := d.OpenVault(""); err == nil {
		t.Fatal("默认主库跟随了同名别名")
	}
	if err := os.Rename(filepath.Join(data, "vault"), filepath.Join(data, "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(data, "vault"), 0700); err != nil {
		t.Fatal(err)
	}
	v, err := d.OpenVault("")
	if err != nil {
		t.Fatal("不能打开默认主库", err)
	}
	if other, err := d.OpenVault(""); err != nil || other != v {
		t.Fatal("未能复用主库")
	}
	if _, err := d.OpenVault(t.TempDir()); err == nil {
		t.Fatal("允许运行中更换主库")
	}
}

func TestVaultRedirect(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	for _, n := range []string{"one", "two"} {
		if err := os.Mkdir(filepath.Join(tmp, n), 0700); err != nil {
			t.Fatal(err)
		}
	}
	makeAlias(t, tmp, "alias", "one")
	d := own(t, t.TempDir())
	defer release(t, d)
	if _, err := d.OpenVault(filepath.Join(tmp, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(tmp, "alias"), filepath.Join(tmp, "prior")); err != nil {
		t.Fatal(err)
	}
	makeAlias(t, tmp, "alias", "two")
	if _, err := d.OpenVault(""); err == nil {
		t.Fatal("主库根被重定向后仍相信原选择")
	}
}

func TestVaultCannotBecomeWriter(t *testing.T) {
	if reflect.TypeFor[*Vault]().ConvertibleTo(reflect.TypeFor[*Sources]()) {
		t.Error("主库可经普通类型转换获得资料库的新建接口")
	}
	s := &Sources{&libraryRoot{name: "vault"}}
	w := SourceWrite{Operation: "O1", Root: s.Identity(), Record: digest([]byte("合成")), Path: "example/C1/对话.md"}
	if w.valid(s) {
		t.Fatal("资料库写入意图接受了主库角色")
	}
}
