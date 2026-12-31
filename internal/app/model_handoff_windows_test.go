package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/model"
	"golang.org/x/sys/windows"
)

// 第二进程只接触父测试新建的隔离主库，在替身同步接管时实际请求三种互斥操作。
func TestOfflineHandoffWindows(t *testing.T) {
	if len(os.Args) == 4 && os.Args[2] == "--" && os.Args[3] == "offline-writer" {
		dir, err := os.Getwd()
		if err != nil || !strings.HasPrefix(filepath.Base(dir), "offline-windows-") {
			t.Fatal("缺少专用子目录")
		}
		file := filepath.Join(dir, "合成编号.md")
		tmp := filepath.Join(dir, "替换稿")
		if err := os.WriteFile(tmp, []byte("替换"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("改写"), 0600); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			t.Fatal("接管期间写入未被阻止")
		}
		for _, err := range []error{os.Rename(file, file+".old"), os.Rename(tmp, file)} {
			if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
				t.Fatal("接管期间改名或替换未被阻止")
			}
		}
		return
	}
	dir, err := os.MkdirTemp(t.TempDir(), "offline-windows-")
	if err != nil {
		t.Fatal(err)
	}
	a, data, target := exportFixture(t)
	a.imeDemo = true
	f := attachDictionaryNote(t, a, data, target, dir, dictionaryNote)
	q := f.choose(t)
	ctx := t.Context()
	if _, err := a.SetModelSettings(ctx, modelChange()); err != nil {
		t.Fatal(err)
	}
	j := submitted(t, a, offlineDecision(t, a, q))
	var accepted, received int
	a.transfer = func(model.Recipient, string, func(string) error) func(context.Context) model.Reply {
		accepted++
		child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestOfflineHandoffWindows$", "--", "offline-writer")
		child.Dir = dir
		child.Env = []string{}
		if err := child.Run(); err != nil {
			t.Error("第二进程未被原件保护拦截", err)
		}
		return func(context.Context) model.Reply {
			received++
			if err := os.WriteFile(f.file, []byte(dictionaryNote+"接管后修改"), 0600); err != nil {
				t.Fatal("响应等待期间未释放文件", err)
			}
			revokeIME(t, a, q.Fields[1].Grant)
			return model.Reply{Content: exampleAnswer, Finish: "stop", Usage: `{"total_tokens":150}`}
		}
	}
	if err := a.runModels(ctx); err != nil {
		t.Fatal(err)
	}
	v := jobsPanel(t, a)
	if accepted != 1 || received != 1 || v.Jobs[0].State != "restricted" || v.Usage.All.Total.Known != "150" {
		t.Fatal("接管与交付边界不符")
	}
	if result, err := a.ModelCandidates(ctx, ModelReview{Job: j.ID, Against: f.base}); err == nil || len(result.Items) > 0 {
		t.Fatal("交付了旧来源")
	}
}
