package local

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

func TestActivateOnce(t *testing.T) {
	dir := t.TempDir()
	d := own(t, dir)
	defer release(t, d)
	const host = "127.0.0.1:32001"
	i, err := d.Announce(host)
	if err != nil {
		t.Fatal(err)
	}
	addr, proof, receipt, err := Activation(dir, false)
	if err != nil || addr != host || proof == receipt || len(proof) < 32 {
		t.Fatal("启动器未能查到可信本机联络信息")
	}
	if _, _, err := i.Accept("invalid"); err == nil {
		t.Fatal("错误凭据不能唤醒")
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			got, manual, err := i.Accept(proof)
			if err == nil {
				if manual || got != receipt {
					t.Error("无法验证原实例")
				}
				wins.Add(1)
			} else if got != "" {
				t.Error("失败交出了凭据")
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("同一个凭据必须且只能生效一次")
	}
	_, next, ack, err := Activation(dir, false)
	if err != nil || next == proof || ack == receipt {
		t.Fatal("一次使用后未轮换")
	}
	if err := i.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := Activation(dir, false); err == nil {
		t.Fatal("退出后仍可联络")
	}
	if _, _, err := i.Accept(next); err == nil {
		t.Fatal("退出后仍可唤醒")
	}
	again, err := d.Announce(host)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := again.Accept(next); err == nil {
		t.Fatal("旧实例凭据重放成功")
	}
	if err := again.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestContactBounds(t *testing.T) {
	dir := t.TempDir()
	d := own(t, dir)
	defer release(t, d)
	for _, bad := range []string{"", "localhost:12", "[::1]:12", "127.0.0.2:54321", "127.0.0.1:0", "127.0.0.1:19/other", "0.0.0.0:50000", "example.com:443"} {
		if err := OpenBrowser(bad); err == nil {
			t.Fatal("浏览器不能打开任意地址")
		}
		if i, err := d.Announce(bad); err == nil {
			_ = i.Close()
			t.Fatal("不安全的地址被接受")
		}
	}
	if _, _, _, err := Activation(dir, false); err == nil {
		t.Fatal("拒绝后留下联络文件")
	}
	if _, err := os.Lstat(filepath.Join(dir, "private", "run")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("查询创建了目录")
	}
	i, err := d.Announce("127.0.0.1:8000")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "private", "run", "contact.json")
	if err := os.WriteFile(file, []byte(`{"host":"invalid.example:123","key":"fake"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if host, p, r, err := Activation(dir, false); err == nil || host != "" || p != "" || r != "" {
		t.Fatal("读取了非法联络文件")
	}
	if err := i.Close(); err == nil {
		t.Fatal("未提示运行信息发生变化")
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("误删未知联络信息")
	}
}

func TestActivationRejectsAmbiguousPath(t *testing.T) {
	path := t.TempDir()
	d := own(t, path)
	defer release(t, d)
	i, err := d.Announce("127.0.0.1:35134")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := i.Close(); err != nil {
			t.Error(err)
		}
	}()
	bad := filepath.Join(path, "other") + string(os.PathSeparator) + ".."
	if _, _, _, err := Activation(bad, false); err == nil {
		t.Fatal("使用了父级跳转后指向的实例")
	}
}

func TestActivationDoesNotProbeLibrary(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	d, err := OpenWorkspace(t.TempDir(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer release(t, d)
	// 即使尝试者看见排他锁，也不允许进入此库读取 private/run。
	if host, proof, _, err := Activation(dir, false); !errors.Is(err, ErrLibrary) || host != "" || proof != "" {
		t.Fatal("试图联系非数据根", err)
	}
}
