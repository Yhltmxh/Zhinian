package app

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/ime"
)

func imeDecision(t *testing.T, a *App) Decision {
	t.Helper()
	head, err := a.policy.Head()
	if err != nil {
		t.Fatal(err)
	}
	return Decision{RequestKey: fmt.Sprintf("%032x", head.Revision+900), ExpectedIdentity: head.Identity, ExpectedRevision: head.Revision}
}

func syntheticRows() []ime.Row {
	return []ime.Row{
		{ID: strings.Repeat("1", 32), Kind: "word", Text: "知年", Code: "zhi nian", Selected: true},
		{ID: strings.Repeat("2", 32), Kind: "phrase", Text: "知年测试短语", Code: "zncs", Selected: true},
		{ID: strings.Repeat("3", 32), Kind: "word", Text: "知年青湖", Code: "zhi nian qing hu", Selected: true},
		{ID: strings.Repeat("4", 32), Kind: "phrase", Text: "知年同码", Code: "znhx", Selected: true},
		{ID: strings.Repeat("5", 32), Kind: "phrase", Text: "排除也保留", Code: "hide", Selected: false},
	}
}

func previewRows(t *testing.T, a *App, from IMERef, rows []ime.Row) IMEPreview {
	t.Helper()
	cmd := IMEPrepare{Decision: imeDecision(t, a), Base: from.Version, Read: from.Read}
	return previewFrom(t, a, cmd, rows)
}

func previewFrom(t *testing.T, a *App, cmd IMEPrepare, rows []ime.Row) IMEPreview {
	t.Helper()
	r, err := a.PrepareIME(t.Context(), cmd)
	if err != nil {
		t.Fatal("接收", err)
	}
	data, err := json.Marshal(map[string]any{"rows": rows})
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.PreviewIME(t.Context(), r.ID, bytes.NewReader(data))
	if err != nil || a.ConfirmDelivery(t.Context(), p) != nil || p.Version != cmd.Base+1 {
		t.Fatal("未按编辑起点产生新版预览", err)
	}
	return p
}

func saveRows(t *testing.T, a *App, from IMERef, rows []ime.Row) IMESaved {
	t.Helper()
	p := previewRows(t, a, from, rows)
	if len(p.Errors) > 0 || len(p.Notices) > 0 {
		t.Fatal("测试输入不应含错误或冲突")
	}
	r, err := a.SaveIME(t.Context(), IMESave{Decision: imeDecision(t, a), Grant: p.Grant})
	if err != nil || r.Version != p.Version || r.Grant == p.Grant {
		t.Fatal("保存失败", err)
	}
	return r
}

func allowVersion(t *testing.T, a *App, n uint64) IMERef {
	t.Helper()
	cmd := IMERead{Decision: imeDecision(t, a), Version: n}
	r, err := a.AllowIMERead(t.Context(), cmd)
	if err != nil || r.Revoked || r.ID == "" {
		t.Fatal("读权", err)
	}
	if replay, err := a.AllowIMERead(t.Context(), cmd); err != nil || replay != r {
		t.Fatal("读权重交异常", err)
	}
	return IMERef{Version: n, Read: r.ID}
}

func openVersion(t *testing.T, a *App, q IMERef) IMEOpened {
	t.Helper()
	v, err := a.OpenIME(t.Context(), q)
	if err != nil || v.IMERef != q || a.ConfirmDelivery(t.Context(), v) != nil {
		t.Fatal("读取失败", err)
	}
	return v
}

func revokeIME(t *testing.T, a *App, id string) {
	t.Helper()
	if _, err := a.Revoke(t.Context(), RevokeCommand{Decision: imeDecision(t, a), Grant: id}); err != nil {
		t.Fatal(err)
	}
}

func TestIMEVersionLifecycle(t *testing.T) {
	dir := t.TempDir()
	a := openApp(t, dir)
	ctx := t.Context()
	empty, err := a.ListIME(ctx)
	if err != nil || empty.Revision != 0 || len(empty.Versions) != 0 || a.ConfirmDelivery(ctx, empty) != nil {
		t.Fatal("初始清单", err)
	}
	p := previewRows(t, a, IMERef{}, syntheticRows())
	if _, err := os.Stat(filepath.Join(dir, "private", "ime")); !os.IsNotExist(err) {
		t.Fatal("临时预览创建了词表目录")
	}
	cmd := IMESave{Decision: imeDecision(t, a), Grant: p.Grant}
	r, err := a.SaveIME(ctx, cmd)
	if err != nil || r.Version != 1 || r.Grant == p.Grant {
		t.Fatal("首次保存", err)
	}
	if a.ConfirmDelivery(ctx, p) == nil || a.ConfirmDelivery(ctx, empty) == nil {
		t.Fatal("已用许可或旧清单还能移交")
	}
	if _, err := a.OpenIME(ctx, IMERef{Version: 1, Read: r.Grant}); err == nil {
		t.Fatal("保存许可可代读")
	}
	h, err := a.ListIME(ctx)
	if err != nil || h.Revision != 1 || len(h.Versions) != 1 || h.Versions[0].Read != "" || h.Versions[0].Saved.IsZero() {
		t.Fatal("无权清单不正确", err)
	}
	if data, err := json.Marshal(h); err != nil || strings.Contains(string(data), "知年") || strings.Contains(string(data), cmd.RequestKey) {
		t.Fatal("清单泄露内容")
	}
	first := allowVersion(t, a, 1)
	if a.ConfirmDelivery(ctx, h) == nil {
		t.Fatal("旧读权清单可交付")
	}
	a.Stop()
	closeApp(t, a)
	a = openApp(t, dir)
	defer closeApp(t, a)
	defer a.Stop()
	replay, err := a.SaveIME(ctx, cmd)
	if err != nil || replay != r {
		t.Fatal("保存回执丢失后未查回", err)
	}
	bad := cmd
	bad.Keep = true
	if _, err := a.SaveIME(ctx, bad); !errors.Is(err, ErrConflict) {
		t.Fatal("同键变参", err)
	}
	one := openVersion(t, a, first)
	if one.Words != 2 || one.Phrases != 2 || len(one.Rows) != 5 || one.Rows[4].Selected || one.Rows[4].Text != "排除也保留" || one.Dictionary != p.Dictionary || one.Table != p.Table || one.Rows[0].ID == syntheticRows()[0].ID {
		t.Fatal("保存的整批与预览不一致或沿用未经核实的新增编号")
	}
	one.Rows[1].Text = "知年第二版"
	one.Rows[2].Text, one.Rows[2].Code = "知年葵湖", "zhi nian kui hu"
	second := saveRows(t, a, first, one.Rows)
	if second.Version != 2 {
		t.Fatal("未另存")
	}
	other := allowVersion(t, a, 2)
	two := openVersion(t, a, other)
	again := openVersion(t, a, first)
	if two.Rows[1].ID != again.Rows[1].ID || again.Rows[1].Text != "知年测试短语" || two.Rows[1].Text != "知年第二版" || !strings.Contains(two.Dictionary, "version: \"2\"") {
		t.Fatal("行号、版本号或旧版变动")
	}
	if _, err := a.OpenIME(ctx, IMERef{Version: 2, Read: first.Read}); err == nil {
		t.Fatal("旧版读权可越版")
	}
	h, err = a.ListIME(ctx)
	if err != nil || h.Revision != 2 || len(h.Versions) != 2 || h.Versions[0].IMERef != other || h.Versions[1].IMERef != first {
		t.Fatal("版本排序或权限异常")
	}
	if _, err := a.PrepareIME(ctx, IMEPrepare{Decision: imeDecision(t, a), Base: 1, Read: first.Read}); !errors.Is(err, ErrConflict) {
		t.Fatal("旧页面能覆盖当前版", err)
	}
	revokeIME(t, a, other.Read)
	if a.ConfirmDelivery(ctx, two) == nil {
		t.Fatal("撤权后迟到正文可交付")
	}
	if v, err := a.OpenIME(ctx, other); err == nil || v.Rows != nil || v.Table != "" {
		t.Fatal("失权仍返回正文")
	}
	fresh := allowVersion(t, a, 2)
	if _, err := a.OpenIME(ctx, other); err == nil || fresh.Read == other.Read {
		t.Fatal("重授复活旧许可")
	}
	openVersion(t, a, fresh)
	revokeIME(t, a, r.Grant)
	openVersion(t, a, first)
}

func TestIMESaveConsent(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	rows := syntheticRows()
	rows[3].Code = "zncs"
	p := previewRows(t, a, IMERef{}, rows)
	c := IMESave{Decision: imeDecision(t, a), Grant: p.Grant}
	if _, err := a.SaveIME(t.Context(), c); err == nil {
		t.Fatal("未确认短码冲突也写入")
	}
	c.Keep = true
	p.Table = "伪造"
	if _, err := a.SaveIME(t.Context(), c); err != nil {
		t.Fatal("确认冲突后不能保存", err)
	}
	q := allowVersion(t, a, 1)
	v := openVersion(t, a, q)
	if strings.Contains(v.Table, "伪造") || len(v.Notices) != 1 {
		t.Fatal("相信客户端预览")
	}
	v.Rows[0].Code = "xxy"
	p = previewRows(t, a, q, v.Rows)
	if len(p.Errors) == 0 {
		t.Fatal("模拟坏拼写未触发")
	}
	if _, err := a.SaveIME(t.Context(), IMESave{Decision: imeDecision(t, a), Grant: p.Grant}); err == nil {
		t.Fatal("允许保存坏行")
	}
	p = previewRows(t, a, q, rows)
	revokeIME(t, a, q.Read)
	if _, err := a.SaveIME(t.Context(), IMESave{Decision: imeDecision(t, a), Grant: p.Grant, Keep: true}); err == nil || a.ConfirmDelivery(t.Context(), p) == nil {
		t.Fatal("撤回来源后仍交付或保存旧选择")
	}
}

func TestIMEConcurrentSave(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	p := previewRows(t, a, IMERef{}, syntheticRows())
	c := IMESave{Decision: imeDecision(t, a), Grant: p.Grant}
	other := c
	other.RequestKey = strings.Repeat("c", 32)
	var wg sync.WaitGroup
	var ok [2]bool
	for i, cmd := range []IMESave{c, other} {
		wg.Go(func() { r, err := a.SaveIME(t.Context(), cmd); ok[i] = err == nil && r.Version == 1 })
	}
	wg.Wait()
	if ok[0] == ok[1] {
		t.Fatal("不同命令并发只允许保存一次")
	}
	h, err := a.ListIME(t.Context())
	if err != nil || h.Revision != 1 {
		t.Fatal("并发发布版本数", err)
	}
}

func TestIMEStalePreview(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := openApp(t, t.TempDir())
		defer closeApp(t, a)
		defer a.Stop()
		p := previewRows(t, a, IMERef{}, syntheticRows())
		c := IMESave{Decision: imeDecision(t, a), Grant: p.Grant}
		time.Sleep(15 * time.Minute)
		synctest.Wait()
		if _, err := a.SaveIME(t.Context(), c); err == nil || a.ConfirmDelivery(t.Context(), p) == nil {
			t.Fatal("过期后可保存")
		}
		if _, err := a.AllowIMERead(t.Context(), IMERead{Decision: imeDecision(t, a), Version: 1}); err == nil {
			t.Fatal("可授权未保存版本")
		}
	})
}
