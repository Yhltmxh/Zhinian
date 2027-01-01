package local

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 关闭后、发布前即使原名仍在，也不能把他人移动、编辑或增加别名的文件纳入尝试。
func TestStagedResponseRequiresOriginalFile(t *testing.T) {
	for _, change := range []string{"replace", "edit", "link", "oversized", "foreign-oversized"} {
		t.Run(change, func(t *testing.T) {
			root := t.TempDir()
			d := own(t, root)
			defer release(t, d)
			id := strings.Repeat("7", 64)
			if _, err := d.SaveSnapshot("attempts", id, 0, []byte(`{"sending":true}`)); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(root, "private", "attempts", id)
			var path string
			var want []byte
			d.ObserveTestCommits(func(area string, rev uint64) {
				if area != "attempts-sealed" || rev != 2 {
					return
				}
				entries, err := os.ReadDir(dir)
				if err != nil {
					t.Fatal(err)
				}
				for _, entry := range entries {
					if strings.HasPrefix(entry.Name(), writingResponse) {
						path = filepath.Join(dir, entry.Name())
					}
				}
				want, err = os.ReadFile(path)
				if err != nil || !bytes.Contains(want, []byte("synthetic")) {
					t.Fatal("未找到同步完成的原件", err)
				}
				switch change {
				case "replace", "foreign-oversized":
					if change == "foreign-oversized" {
						want = append(want, make([]byte, SnapshotLimit+1025-len(want))...)
					}
					if err = os.Rename(path, filepath.Join(dir, "parked")); err == nil {
						err = os.WriteFile(path, want, 0600)
					}
				case "oversized":
					want = append(want, make([]byte, SnapshotLimit+1025-len(want))...)
					err = os.WriteFile(path, want, 0600)
				case "edit":
					want = bytes.Replace(want, []byte("synthetic"), []byte("different"), 1)
					err = os.WriteFile(path, want, 0600)
				case "link":
					err = os.Link(path, filepath.Join(dir, "alias"))
				}
				if err != nil {
					t.Fatal(err)
				}
			})
			if _, err := d.SaveStagedResponse(id, 1, []byte(`{"text":"synthetic"}`), func() bool { return true }); err == nil || path == "" {
				t.Fatal("未拦住关闭后变化的暂存件")
			}
			if current, err := d.ReadSnapshot("attempts", id); err != nil || current.Revision != 1 {
				t.Fatal("两代被外来改动破坏", err)
			}
			// 替换件不属本次写入。原件身份相同但内容或链接异常时须保留现场并报告。
			if err := d.DiscardResponseWrites(id); (err == nil) != (change == "replace" || change == "foreign-oversized") {
				t.Fatal("清理未区分外来文件和受损原件", err)
			}
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
				t.Fatal("变化的文件被清理或改写", err)
			}
		})
	}
}

// 只有清掉自己未发布的原件、旧快照保持原代次时，调用方才能另记无正文回执。
func TestStagedResponseExpiredAtPublish(t *testing.T) {
	root := t.TempDir()
	d := own(t, root)
	defer release(t, d)
	id := strings.Repeat("8", 64)
	if _, err := d.SaveSnapshot("attempts", id, 0, []byte(`{"sending":true}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SaveStagedResponse(id, 1, []byte(`{"text":"synthetic"}`), nil); err == nil {
		t.Fatal("缺少复核函数仍然发布")
	}
	if _, err := d.SaveStagedResponse(id, 1, []byte(`{"text":"synthetic"}`), func() bool { return false }); !errors.Is(err, ErrStageExpired) {
		t.Fatal("失权后未能确认清理", err)
	}
	s, err := d.ReadSnapshot("attempts", id)
	if err != nil || s.Revision != 1 {
		t.Fatal("失权仍发布了新一代", err)
	}
	files, err := os.ReadDir(filepath.Join(root, "private", "attempts", id))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasPrefix(f.Name(), writingResponse) {
			t.Error("遗留了未发布的暂存")
		}
	}
}
