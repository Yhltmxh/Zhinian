package app

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const imeJSON = `{"rows":[{"id":"11111111111111111111111111111111","kind":"word","text":"知年","code":"zhi nian","selected":true}]}`

func prepareIME(t *testing.T, a *App, k string) string {
	t.Helper()
	cmd := IMEPrepare{Decision: decide(t, a, k)}
	r, err := a.PrepareIME(t.Context(), cmd)
	if err != nil || r.ID == "" || r.Revoked {
		t.Fatal("未批准本次接收", err)
	}
	if next, err := a.PrepareIME(t.Context(), cmd); err != nil || next != r {
		t.Fatal("接收决定重交改变范围")
	}
	return r.ID
}

func TestIMEOnlyAfterPermission(t *testing.T) {
	root := t.TempDir()
	a := openApp(t, root)
	defer closeApp(t, a)
	defer a.Stop()
	deny := func(grant string) {
		t.Helper()
		src := strings.NewReader(imeJSON)
		p, err := a.PreviewIME(t.Context(), grant, src)
		if err == nil || p.Dictionary != "" || src.Len() != len(imeJSON) {
			t.Fatal("未授权、串用或重复接收读取了正文")
		}
	}
	deny("")
	deny("G" + strings.Repeat("5", 64))
	deny(uploadTicket(t, a, "1", 1).Grant)
	id := prepareIME(t, a, "2")
	p, err := a.PreviewIME(t.Context(), id, strings.NewReader(imeJSON))
	if err != nil || p.Grant != id || p.Words != 1 || !strings.HasSuffix(p.Dictionary, "知年\tzhi nian\t100\n") || a.ConfirmDelivery(t.Context(), p) != nil {
		t.Fatal("未交付本批词表", err)
	}
	deny(id)
	if _, err := a.Revoke(t.Context(), RevokeCommand{Decision: decide(t, a, "3"), Grant: id}); err != nil {
		t.Fatal(err)
	}
	if a.ConfirmDelivery(t.Context(), p) == nil {
		t.Fatal("可交付撤权前的预览")
	}
	if err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == "ime" || entry.Name() == "tasks" {
				t.Error("未保存已创建词表或任务")
			}
			return nil
		}
		if entry.Name() == ".zhinian.lock" {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Contains(raw, []byte("知年")) || bytes.Contains(raw, []byte("zhi nian")) {
			t.Error("未保存已落盘词条")
		}
		return nil
	}); err != nil {
		t.Fatal("无法核实合成根目录")
	}
}

func TestIMEBodyLimits(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	for i, bad := range []string{
		imeJSON + "{}", `{"rows":null}`, `{"rows":[null]}`, strings.Replace(imeJSON, `"word"`, `"word","kind":"word"`, 1),
		strings.Replace(imeJSON, "true", "null", 1), strings.Replace(imeJSON, `,"selected":true`, "", 1),
		strings.Replace(imeJSON, "知年", "知\xff", 1), strings.Replace(imeJSON, "知年", `\ud801`, 1),
		strings.Replace(imeJSON, "true", `true,"weight":900`, 1),
		strings.Repeat(" ", 1<<20-len(imeJSON)+1) + imeJSON,
	} {
		id := prepareIME(t, a, fmt.Sprintf("%x", i))
		p, err := a.PreviewIME(t.Context(), id, strings.NewReader(bad))
		if err == nil || p.Dictionary != "" || strings.Contains(err.Error(), "知年") || len(bad) > 1<<20 && !errors.Is(err, ErrUploadLimit) {
			t.Errorf("未拒绝坏输入 %d", i)
		}
		if _, err := a.PreviewIME(t.Context(), id, strings.NewReader(imeJSON)); err == nil {
			t.Fatal("坏输入后仍可重放")
		}
	}
	body := imeJSON + strings.Repeat(" ", 1<<20-len(imeJSON))
	if p, err := a.PreviewIME(t.Context(), prepareIME(t, a, "a"), strings.NewReader(body)); err != nil || p.Words != 1 {
		t.Fatal("1 MiB 临界值被拒绝", err)
	}
	if p, err := a.PreviewIME(t.Context(), prepareIME(t, a, "b"), io.MultiReader(strings.NewReader(imeJSON), errReader{})); err == nil || p.Words != 0 || strings.Contains(err.Error(), "禁止回显") {
		t.Fatal("断线时交付或泄密")
	}
}

func TestIMEIntakeRevoked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := openApp(t, t.TempDir())
		defer closeApp(t, a)
		defer a.Stop()
		id := prepareIME(t, a, "1")
		// 卡在消费许可之后，验证撤销能实际中断读取，而不只是在页面隐藏结果。
		r, w := io.Pipe()
		defer r.Close()
		defer w.Close()
		done := make(chan error, 1)
		go func() { _, err := a.PreviewIME(t.Context(), id, r); done <- err }()
		synctest.Wait()
		if _, err := a.Revoke(t.Context(), RevokeCommand{Decision: decide(t, a, "2"), Grant: id}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("已撤销仍交付")
			}
		default:
			t.Fatal("读取未中断")
		}
		id = prepareIME(t, a, "3")
		p, err := a.PreviewIME(t.Context(), id, strings.NewReader(imeJSON))
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(15 * time.Minute)
		if a.ConfirmDelivery(t.Context(), p) == nil {
			t.Fatal("过期后仍交付")
		}
	})
}

// 先在 JSON 边界停下，不能为 1 MiB 内的数十万个空对象分配整张表，或继续解码第 1001 行。
func TestIMERejectsExcessBeforeBinding(t *testing.T) {
	body := `{"rows":[` + strings.Repeat(`{},`, 1000) + `{"selected":123}]}`
	if _, err := readIMERows(strings.NewReader(body)); !errors.Is(err, ErrUploadLimit) {
		t.Fatal("先解析了超限行", err)
	}
}
