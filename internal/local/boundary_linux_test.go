package local

import (
	"os"
	"path/filepath"
	"testing"
)

// 即使旧句柄仍有效，私有区或整个数据根被移入资料库后也不能继续写。
func TestMovedPrivateBoundary(t *testing.T) {
	for _, move := range []string{"data", "data/private", "data/private/run"} {
		t.Run(move, func(t *testing.T) {
			temp := t.TempDir()
			d := own(t, filepath.Join(temp, "data"))
			defer release(t, d)
			if _, err := d.SaveSnapshot("items", "id", 0, []byte("{}")); err != nil {
				t.Fatal(err)
			}
			i, err := d.Announce("127.0.0.1:43210")
			if err != nil {
				t.Fatal(err)
			}
			proof := i.current.proof("open")
			path := filepath.Join(temp, move)
			if err := os.Rename(path, filepath.Join(temp, "elsewhere")); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
			if _, _, err := i.Accept(proof); err == nil {
				t.Error("仍可轮换凭据")
			}
			if err := i.Close(); err == nil {
				t.Error("仍可清理已移出私有区的文件")
			}
			if move == "data/private/run" {
				return
			}
			if _, err := d.SnapshotIDs("items"); err == nil {
				t.Error("仍可列目录")
			}
			if _, err := d.ReadSnapshot("items", "id"); err == nil {
				t.Error("仍可读")
			}
			if _, err := d.SaveSnapshot("items", "id", 1, []byte("{}")); err == nil {
				t.Error("仍可写")
			}
			if i, err := d.Announce("127.0.0.1:43210"); err == nil {
				t.Error("仍可发布新凭据")
				if err := i.Close(); err != nil {
					t.Error(err)
				}
			}
		})
	}
}
