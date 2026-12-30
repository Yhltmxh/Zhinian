package local

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type brokenWriter struct {
	short              bool
	write, sync, close error
	calls              string
}

func (f *brokenWriter) Write(p []byte) (int, error) {
	f.calls += "w"
	if f.short {
		return len(p) - 1, f.write
	}
	return len(p), f.write
}
func (f *brokenWriter) Sync() error  { f.calls += "s"; return f.sync }
func (f *brokenWriter) Close() error { f.calls += "c"; return f.close }

func TestWriteAllOrFail(t *testing.T) {
	writeErr := errors.New("写失败")
	syncErr := errors.New("同步失败")
	closeErr := errors.New("关闭失败")
	for _, tc := range []struct {
		file  brokenWriter
		calls string
		want  error
	}{
		{brokenWriter{}, "wsc", nil},
		{brokenWriter{short: true}, "wc", io.ErrShortWrite},
		{brokenWriter{short: true, write: writeErr}, "wc", writeErr},
		{brokenWriter{sync: syncErr, close: closeErr}, "wsc", syncErr},
		{brokenWriter{close: closeErr}, "wsc", closeErr},
	} {
		err := writeAndClose(&tc.file, []byte("完整写入"))
		if !errors.Is(err, tc.want) || tc.file.calls != tc.calls || tc.file.close != nil && !errors.Is(err, closeErr) {
			t.Errorf("写入、同步、关闭结果不符 %q %v", tc.file.calls, err)
		}
	}
}

func save(t *testing.T, d *Data, id string, rev uint64) Snapshot {
	t.Helper()
	body := []byte(fmt.Sprintf(`{"progress":%d}`, rev+1))
	s, err := d.SaveSnapshot("tasks", id, rev, body)
	if err != nil || s.Revision != rev+1 || s.Updated.IsZero() || !bytes.Equal(s.Body, body) {
		t.Fatal("未保存完整版本", rev, err)
	}
	return s
}

func TestSnapshots(t *testing.T) {
	dir := t.TempDir()
	d := own(t, dir)
	if _, err := d.ReadSnapshot("tasks", "J1"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("无签收应为不存在")
	}
	s := save(t, d, "J1", 0)
	save(t, d, "J2", 0)
	release(t, d)
	d = own(t, dir)
	defer release(t, d)
	again, err := d.ReadSnapshot("tasks", "J1")
	if err != nil || again.Revision != s.Revision || !again.Updated.Equal(s.Updated) || !bytes.Equal(again.Body, s.Body) {
		t.Fatal("重启后记录改变", err)
	}
	ids, err := d.SnapshotIDs("tasks")
	if err != nil || !slices.Equal(ids, []string{"J1", "J2"}) {
		t.Fatal("未找回签收", err)
	}
	if _, err := d.SaveSnapshot("tasks", "J1", 0, []byte("{}")); !errors.Is(err, ErrRevision) {
		t.Fatal("接受过时修订", err)
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := d.SaveSnapshot("tasks", "J1", 1, []byte(`{"approved":false}`)); err == nil {
				wins.Add(1)
			} else if !errors.Is(err, ErrRevision) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("并发更新没有唯一的成功者")
	}
	save(t, d, "J1", 2)
}

func TestIsolateBadGeneration(t *testing.T) {
	for _, problem := range []string{"截断当前", "修改正文", "丢上一代", "丢当前", "丢两代", "跨记录", "代际缺口", "硬链接", "相邻不同链"} {
		t.Run(problem, func(t *testing.T) {
			dir := t.TempDir()
			d := own(t, dir)
			defer release(t, d)
			root := filepath.Join(dir, "private", "tasks")
			path := filepath.Join(root, "J1", "1.json")
			previous := filepath.Join(root, "J1", "0.json")
			read := func(path string) []byte {
				b, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			put := func(path string, b []byte) {
				if err := os.WriteFile(path, b, 0600); err != nil {
					t.Fatal(err)
				}
			}
			remove := func(path string) {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			save(t, d, "J2", 0)
			save(t, d, "J1", 0)
			stale := read(previous)
			save(t, d, "J1", 1)
			if problem == "相邻不同链" {
				other := own(t, t.TempDir())
				defer release(t, other)
				save(t, other, "J1", 0)
				save(t, other, "J1", 1)
				stale = read(filepath.Join(other.private.Name(), "tasks", "J1", "0.json"))
			}
			save(t, d, "J1", 2)
			b := read(path)
			switch problem {
			case "截断当前":
				put(path, b[:len(b)/2])
			case "修改正文":
				put(path, bytes.Replace(b, []byte(`"progress":3`), []byte(`"progress":9`), 1))
			case "丢上一代":
				remove(previous)
			case "丢当前":
				remove(path)
			case "丢两代":
				remove(path)
				remove(previous)
			case "跨记录":
				put(path, read(filepath.Join(root, "J2", "1.json")))
			case "代际缺口", "相邻不同链":
				put(previous, stale)
			case "硬链接":
				if err := os.Link(path, filepath.Join(dir, "alias")); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := d.ReadSnapshot("tasks", "J1"); !errors.Is(err, ErrDamaged) || errors.Is(err, os.ErrNotExist) {
				t.Fatal("损坏不能回退或当成新任务", err)
			}
			if _, err := d.SaveSnapshot("tasks", "J1", 3, []byte("{}")); !errors.Is(err, ErrDamaged) {
				t.Fatal("不能覆写损坏记录", err)
			}
			if _, err := d.ReadSnapshot("tasks", "J2"); err != nil {
				t.Fatal("健康记录受连累", err)
			}
		})
	}
}

func TestSnapshotBounds(t *testing.T) {
	dir := t.TempDir()
	d := own(t, dir)
	defer release(t, d)
	for _, bad := range []string{"", "..", "../J", "dir/sub", `..\J`, ".obsidian", "C:stream", "CON", "Lpt1", "J. ", strings.Repeat("J", 129)} {
		if _, err := d.SaveSnapshot("tasks", bad, 0, []byte("{}")); err == nil {
			t.Errorf("接受非法 ID %q", bad)
		}
		if _, err := d.SnapshotIDs(bad); err == nil {
			t.Errorf("接受非法区域 %q", bad)
		}
	}
	for _, body := range []string{"", `{"duplicate":1,"duplicate":2}`, "[", `"` + strings.Repeat("x", 8<<20) + `"`} {
		if _, err := d.SaveSnapshot("tasks", "J1", 0, []byte(body)); err == nil {
			t.Fatal("接受错误或超限输入")
		}
	}
	if ids, err := d.SnapshotIDs("tasks"); err != nil || len(ids) != 0 {
		t.Fatal("坏输入已发布")
	}
	if err := os.Mkdir(filepath.Join(dir, "private", "other"), 0700); err != nil {
		t.Fatal(err)
	}
	makeAlias(t, filepath.Join(dir, "private"), "redirect", "other")
	if _, err := d.SaveSnapshot("redirect", "J1", 0, []byte("{}")); err == nil {
		t.Fatal("穿过私有区别名")
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "private", "other")); err != nil || len(entries) > 0 {
		t.Fatal("改动了别名目标")
	}
}

func TestPendingIsNotAReceipt(t *testing.T) {
	dir := t.TempDir()
	d := own(t, dir)
	defer release(t, d)
	save(t, d, "J1", 0)
	root := filepath.Join(dir, "private", "tasks")
	// 在发布目录前强停，即使两个文件完整也不能当作已签收。
	if err := os.Rename(filepath.Join(root, "J1"), filepath.Join(root, ".pending-leftover")); err != nil {
		t.Fatal(err)
	}
	ids, err := d.SnapshotIDs("tasks")
	if err != nil || len(ids) != 0 {
		t.Fatal("未发布的记录被排入执行")
	}
	if _, err := d.SaveSnapshot("tasks", "J1", 1, []byte("{}")); !errors.Is(err, ErrDamaged) {
		t.Fatal("更新时误认失踪的记录为首次创建", err)
	}
	save(t, d, "J1", 0)
}

func TestSnapshotNormalizedBody(t *testing.T) {
	d := own(t, t.TempDir())
	defer release(t, d)
	input := []byte("  {  \"original\" : \"空 格 <img>\",  \"n\": 9007199254740993 }  ")
	wrote, err := d.SaveSnapshot("tasks", "J", 0, input)
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.ReadSnapshot("tasks", "J")
	if err != nil || !bytes.Equal(wrote.Body, got.Body) || !bytes.Equal(got.Body, []byte(`{"original":"空 格 <img>","n":9007199254740993}`)) {
		t.Fatal("返回的 JSON 与存储的字节不一致，或数值被改写", err)
	}
}

func TestNilNeverPublishes(t *testing.T) {
	d := own(t, t.TempDir())
	defer release(t, d)
	for _, rev := range []uint64{0, 1} {
		if rev == 1 {
			save(t, d, "J", 0)
		}
		for _, data := range [][]byte{nil, {}, []byte("null"), []byte(" null ")} {
			if _, err := d.SaveSnapshot("tasks", "J", rev, data); err == nil {
				t.Errorf("修订 %d 接受了空正文", rev)
			}
			s, err := d.ReadSnapshot("tasks", "J")
			if rev == 0 && !errors.Is(err, os.ErrNotExist) || rev == 1 && (err != nil || s.Revision != 1 || string(s.Body) != `{"progress":1}`) {
				t.Fatalf("修订 %d 空正文改变已有状态", rev)
			}
		}
	}
}

func TestSnapshotAccessChange(t *testing.T) {
	for _, level := range []string{".", "tasks", "tasks/J", "tasks/J/1.json"} {
		t.Run(level, func(t *testing.T) {
			dir := t.TempDir()
			d := own(t, dir)
			defer release(t, d)
			save(t, d, "J", 0)
			path := filepath.Join(dir, "private", level)
			if err := os.Chmod(path, 0755); err != nil {
				t.Fatal(err)
			}
			unchanged := recordPermissions(t, path)
			if _, err := d.ReadSnapshot("tasks", "J"); err == nil {
				t.Error("从开放的记录读取了输入")
			}
			if _, err := d.SaveSnapshot("tasks", "J", 1, []byte("{}")); err == nil {
				t.Error("继续在开放的路径写入")
			}
			unchanged()
			if level != "tasks" && level != "." {
				if _, err := d.SaveSnapshot("tasks", "K", 0, []byte("{}")); err != nil {
					t.Fatal("独立记录被阻塞", err)
				}
			}
		})
	}
}

func TestSnapshotDesktopFile(t *testing.T) {
	dir := t.TempDir()
	d := own(t, dir)
	defer release(t, d)
	save(t, d, "J", 0)
	if err := os.WriteFile(filepath.Join(dir, "private", "tasks", "desktop.ini"), []byte("ignored"), 0600); err != nil {
		t.Fatal(err)
	}
	ids, err := d.SnapshotIDs("tasks")
	if err != nil || !slices.Equal(ids, []string{"J"}) {
		t.Fatal("额外的系统文件不能使整区记录失踪")
	}
}

func TestIsolateRedirectedKey(t *testing.T) {
	dir := t.TempDir()
	d := own(t, dir)
	defer release(t, d)
	save(t, d, "J1", 0)
	makeAlias(t, filepath.Join(dir, "private", "tasks"), "J2", "J1")
	if _, err := d.ReadSnapshot("tasks", "J2"); !errors.Is(err, ErrDamaged) {
		t.Fatal("重定向记录应隔离", err)
	}
	if _, err := d.SaveSnapshot("tasks", "J2", 0, []byte("{}")); !errors.Is(err, ErrDamaged) {
		t.Fatal("别名不得当成新任务")
	}
	if s, err := d.ReadSnapshot("tasks", "J1"); err != nil || s.Revision != 1 {
		t.Fatal("原任务被改动")
	}
}

func TestSnapshotPrefixIsolation(t *testing.T) {
	dir := t.TempDir()
	d := own(t, dir)
	defer release(t, d)
	for _, key := range []string{"D2-C", "D1-z", "D1-a", "D10-other"} {
		save(t, d, key, 0)
	}
	if err := os.Mkdir(filepath.Join(dir, "private", "tasks", "不明文件夹"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SnapshotIDs("tasks"); !errors.Is(err, ErrDamaged) {
		t.Fatal("全区枚举忽略了异常名称")
	}
	if _, err := d.SnapshotIDsWithPrefix("tasks", "../"); err == nil {
		t.Fatal("不应接受路径")
	}
	if ids, err := d.SnapshotIDsWithPrefix("tasks", "D1-"); err != nil || !slices.Equal(ids, []string{"D1-a", "D1-z"}) {
		t.Fatal("未按前缀隔离并排序", err)
	}
	save(t, d, "d1-another", 0)
	if _, err := d.SnapshotIDsWithPrefix("tasks", "D1-"); !errors.Is(err, ErrDamaged) {
		t.Fatal("未拒绝大小写不一致的同组记录")
	}
}
