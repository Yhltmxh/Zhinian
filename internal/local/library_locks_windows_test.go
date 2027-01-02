package local

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLockAreaRejectedBeforeDataCreation(t *testing.T) {
	for _, kind := range []string{"inherited", "junction", "file"} {
		t.Run(kind, func(t *testing.T) {
			base, vault := t.TempDir(), t.TempDir()
			t.Setenv("LOCALAPPDATA", base)
			const name = "ZhinianLibraryLocks"
			path := filepath.Join(base, name)
			var err error
			switch kind {
			case "inherited":
				err = os.Mkdir(path, 0700)
			case "junction":
				makeAlias(t, base, name, vault)
			case "file":
				err = os.WriteFile(path, []byte("private marker"), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			data := filepath.Join(t.TempDir(), "new")
			d, err := OpenWorkspace(data, vault, "")
			if d != nil {
				release(t, d)
				t.Fatal("接受了不可信的库锁位置")
			}
			if !errors.Is(err, ErrLibrary) || errors.Is(err, ErrInUse) {
				t.Fatal("挂库失败不能唤醒其他实例")
			}
			reason := map[string]string{"inherited": "权限", "junction": "重定向", "file": "身份"}[kind]
			if !strings.Contains(err.Error(), reason) || strings.Contains(err.Error(), base) {
				t.Error("未返回对应的脱敏挂库原因", reason)
			}
			if _, err := os.Stat(data); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("锁目录预检失败仍创建了数据根")
			}
			if entries, err := os.ReadDir(vault); err != nil || len(entries) != 0 {
				t.Fatal("写入了主库")
			}
		})
	}
}

// 应用包缓存必须是缓存根下的完整四级目录。普通联接即使同名、同卷也不能作为重定向依据。
func TestLockAreaPackageLocation(t *testing.T) {
	base := t.TempDir()
	pkg := filepath.Join(base, "Packages", "Example_abc")
	parent := filepath.Join(pkg, "LocalCache", "Local")
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	if !packageCacheParent(base, parent) {
		t.Fatal("没有识别完整的应用包缓存")
	}
	makeAlias(t, pkg, "alias", "LocalCache")
	makeAlias(t, filepath.Dir(pkg), "Other_def", "Example_abc")
	for _, path := range []string{
		filepath.Dir(pkg), pkg, filepath.Dir(parent), filepath.Join(parent, "extra"),
		filepath.Join(pkg, "alias", "Local"), filepath.Join(base, "Packages", "Other_def", "LocalCache", "Local"),
		filepath.Join(base, "Packages", "missing", "LocalCache", "Local"), t.TempDir(),
	} {
		if packageCacheParent(base, path) {
			t.Error("把非包缓存、缺失目录或联接当作可信应用位置")
		}
	}
}

func TestLockAreaOrdinaryCacheIsNotPackageStorage(t *testing.T) {
	// 自选的独立临时缓存不会因为库目录名恰好与包目录相同就发生系统重定向。
	base := t.TempDir()
	t.Setenv("LOCALAPPDATA", base)
	vault := filepath.Join(base, "Packages")
	if err := os.Mkdir(vault, 0700); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(base, "Temp", "words")
	for range 2 {
		d, err := OpenWorkspace(data, vault, "")
		if err != nil {
			t.Fatal("普通缓存下的同名库无法挂载")
		}
		release(t, d)
	}
	if files, err := os.ReadDir(vault); err != nil || len(files) != 0 {
		t.Fatal("在用户主库中留下运行文件")
	}
}

// 用两个独立目录模拟系统返回的逻辑缓存和实际父级。普通临时目录不会触发应用包虚拟化。
func TestLockAreaPhysicalBinding(t *testing.T) {
	cache, vault := t.TempDir(), t.TempDir()
	parent := filepath.Join(cache, "Packages", "Example_abc", "LocalCache", "Local")
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	root := testRoot(t, parent)
	if err := makePrivate(root, lockAreaName); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(parent, lockAreaName)
	t.Setenv("LOCALAPPDATA", parent)
	fi, err := os.Stat(vault)
	if err != nil {
		t.Fatal(err)
	}
	site, err := locateLockArea(fi, vault)
	if err != nil {
		t.Fatal(err)
	}
	site.cache = cache
	t.Setenv("LOCALAPPDATA", cache)
	s, err := pinLibrary("vault", vault, vault)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := s.close(); err != nil {
			t.Error(err)
		}
	}()
	lock, err := s.libraryLockFile(site, fi)
	if err != nil || lock.Close() != nil {
		t.Fatal("实际父级下没有持有库锁")
	}
	if _, err := os.Stat(filepath.Join(path, s.Identity(), leaseName)); err != nil {
		t.Fatal("没有按原库身份建立文件锁")
	}
	if _, err := os.Stat(filepath.Join(cache, lockAreaName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("回落到了另一处锁目录")
	}
	if err := os.Rename(path, path+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := makePrivate(root, lockAreaName); err != nil {
		t.Fatal(err)
	}
	if lock, err := s.libraryLockFile(site, fi); err == nil {
		lock.Close()
		t.Fatal("接受了另一份同名且权限相同的目录")
	}
	if files, err := os.ReadDir(path); err != nil || len(files) != 0 {
		t.Fatal("在替换后的目录中新建了锁")
	}
}
