package app

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/ime"
)

// 三份独立回执模拟只挂载第一版，第二版只导出，第三版准备替换。
func imeSkipped(t *testing.T, a *App) (IMERef, IMERef, IMERef) {
	t.Helper()
	saveRows(t, a, IMERef{}, syntheticRows())
	first := allowVersion(t, a, 1)
	rows := openVersion(t, a, first).Rows
	rows[2].Selected = false
	saveRows(t, a, first, rows)
	second := allowVersion(t, a, 2)
	rows = append(rows, ime.Row{ID: strings.Repeat("f", 32), Kind: "phrase", Text: "第三版新增", Code: "znsb", Selected: true})
	saveRows(t, a, second, rows)
	return first, second, allowVersion(t, a, 3)
}

func TestIMECompareSelected(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	one, two, three := imeSkipped(t, a)
	q := IMECompare{From: one, To: three, Revision: 3}
	v, err := a.CompareIME(t.Context(), q)
	if err != nil || v.IMECompare != q || a.ConfirmDelivery(t.Context(), v) != nil || v.BeforeCount != 4 || v.AfterCount != 4 ||
		len(v.Changes.Unchanged) != 3 || len(v.Changes.Added) != 1 || len(v.Changes.Removed) != 1 || v.Changes.Removed[0].Text != "知年青湖" || v.Changes.Added[0].Text != "第三版新增" {
		t.Fatal("跨版比较漏报增删", err)
	}
	if raw, err := json.Marshal(v); err != nil || strings.Contains(string(raw), "排除也保留") {
		t.Fatal("比较夹带未选内容")
	}
	for _, bad := range []IMECompare{{From: one, To: two, Revision: 1}, {From: one, To: one, Revision: 3}, {From: one, To: IMERef{Version: 2, Read: one.Read}, Revision: 3}, {To: two, Revision: 3}} {
		if _, err := a.CompareIME(t.Context(), bad); err == nil {
			t.Fatal("比较接受过期、无效或未获权的版本")
		}
	}
	revokeIME(t, a, one.Read)
	if a.ConfirmDelivery(t.Context(), v) == nil {
		t.Fatal("比较交付未复核起点")
	}
	oneAgain := allowVersion(t, a, 1)
	if _, err := a.CompareIME(t.Context(), q); !errors.Is(err, ErrDenied) {
		t.Fatal("重授权冒充原始授权")
	}
	q.From = oneAgain
	v, err = a.CompareIME(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	revokeIME(t, a, three.Read)
	if a.ConfirmDelivery(t.Context(), v) == nil {
		t.Fatal("比较交付未复核终点")
	}
}

func TestIMEComparisonDamagedBeforeDelivery(t *testing.T) {
	root := t.TempDir()
	a := openApp(t, root)
	defer closeApp(t, a)
	defer a.Stop()
	r := saveRows(t, a, IMERef{}, syntheticRows())
	from := allowVersion(t, a, 1)
	saveRows(t, a, from, openVersion(t, a, from).Rows)
	to := allowVersion(t, a, 2)
	res, err := a.CompareIME(t.Context(), IMECompare{From: from, To: to, Revision: 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "private", "ime", "version-"+r.Grant), filepath.Join(root, "lost")); err != nil {
		t.Fatal(err)
	}
	if err := a.ConfirmDelivery(t.Context(), res); !errors.Is(err, ErrStorage) {
		t.Fatal("交付前旧版损坏仍显示差异", err)
	}
}

func TestIMEDeploymentBasis(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	first, last, out := imeSkipped(t, a)
	refs := imeSources{Output: out, Last: last, Baseline: first}
	check := func(r imeSources) (IMEOpened, *ime.Difference, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		b, err := a.imeBook(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return a.imeImpact(t.Context(), b, r)
	}
	opened, d, err := check(refs)
	if err != nil || opened.IMERef != out || d == nil || len(d.Added) != 1 || len(d.Removed) != 1 || d.Removed[0].Text != "知年青湖" {
		t.Fatal("误用上次导出当作部署基准", err)
	}
	refs.Baseline = IMERef{}
	empty := openVersion(t, a, out).Rows
	for i := range empty {
		if empty[i].Kind == "word" {
			empty[i].Selected = false
		}
	}
	saveRows(t, a, out, empty)
	refs.Output = allowVersion(t, a, 4)
	opened, d, err = check(refs)
	if err != nil || d != nil || opened.Words != 0 || opened.Phrases != 3 || opened.Dictionary == "" {
		t.Fatal("未知基准推断了数量或没有展示完整空表", err)
	}
	refs.Baseline = first
	revokeIME(t, a, first.Read)
	if _, _, err := check(refs); !errors.Is(err, ErrDenied) {
		t.Fatal("所选部署基准失权后被静默视为未知", err)
	}
	refs.Baseline = IMERef{}
	revokeIME(t, a, last.Read)
	if _, _, err := check(refs); !errors.Is(err, ErrDenied) {
		t.Fatal("基准未知时忽略目标上次发布的读权", err)
	}
	refs.Last = IMERef{}
	if _, d, err := check(refs); err != nil || d != nil {
		t.Fatal("独立空目录首版不应推断增删", err)
	}
}
