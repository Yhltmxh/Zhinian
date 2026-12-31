package app

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Linux 上用不配合共享锁的外部写入复现最后窗口。在恢复取锁或检查已发布成品时改变合成文件，
// 不依赖磁盘耗时、轮询次数或产品测试开关。Windows 由共享模式直接阻止这种写入。
type changeAtIMEReview struct {
	context.Context
	file    string
	point   string
	changed bool
}

func (c *changeAtIMEReview) Err() error {
	if !c.changed {
		var pcs [20]uintptr
		frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs[:])])
		for {
			frame, more := frames.Next()
			if strings.HasSuffix(frame.Function, c.point) {
				c.changed = os.WriteFile(c.file, []byte(dictionaryNote+"核账中外改"), 0600) == nil
				break
			}
			if !more {
				break
			}
		}
	}
	return c.Context.Err()
}

func TestIMEWordLateRecoveryChange(t *testing.T) {
	for _, at := range []string{"取锁", "清理前", "补回执前"} {
		t.Run(at, func(t *testing.T) { changeBeforeRecovery(t, at) })
	}
}

func changeBeforeRecovery(t *testing.T, at string) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	_, rows := chosenTrial(t, f, "sample")
	commitRows(t, a, acceptRows(t, a, f.base, rows))
	ref := allowVersion(t, a, 2)
	mode := "first"
	if at == "清理前" {
		_, first := exportOffer(t, a, exportQuery(t, a, f.base, "first", ""))
		finishExport(t, a, first)
		mode = "unknown"
	}
	_, cmd := exportOffer(t, a, exportQuery(t, a, ref, mode, ""))
	j := queueExport(t, a, cmd)
	w, err := a.startIMEExport(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer w.done()
	if err := w.stage(); err != nil {
		t.Fatal(err)
	}
	point := ".(*IMETarget).VerifyIME"
	folder := "." + j.ID + ".part"
	if at == "取锁" {
		point = ".(*Policy).AcquireIMEReview"
	}
	if at == "补回执前" {
		i, err := w.intent()
		if err != nil {
			t.Fatal(err)
		}
		err = i.move(ctx)
		i.release()
		if err != nil {
			t.Fatal(err)
		}
		folder = j.ID
	}
	during := &changeAtIMEReview{Context: ctx, file: f.file, point: point}
	if err := a.settleIME(during, j.ID, ErrStopped); err != nil || !during.changed {
		t.Fatal("未在核账窗口外改", err)
	}
	if p := exportPanel(t, a); p.Jobs[0].State != "review" {
		t.Error("核账期间来源变化未停下")
	}
	if _, err := os.Stat(filepath.Join(f.target, folder)); err != nil {
		t.Fatal("未保留完整现场")
	}
}
