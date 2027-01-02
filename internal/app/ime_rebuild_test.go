package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/ime"
)

func imeRestricted(t *testing.T, a *App) (IMERef, IMESaved, []ime.Row) {
	t.Helper()
	saveRows(t, a, IMERef{}, syntheticRows())
	ref := allowVersion(t, a, 1)
	rows := openVersion(t, a, ref).Rows
	other := slices.Clone(rows)
	other[1].Text = "仅第二版可见"
	other[2].Selected = false
	r := saveRows(t, a, ref, other)
	two := allowVersion(t, a, 2)
	revokeIME(t, a, two.Read)
	return ref, r, rows
}

func rebuildIME(t *testing.T, a *App, base uint64, from IMERef, rows []ime.Row) IMESaved {
	t.Helper()
	p := previewFrom(t, a, IMEPrepare{Decision: imeDecision(t, a), Base: base, RebuildFrom: from.Version, RebuildEmpty: from.Version == 0, Read: from.Read}, rows)
	cmd := IMESave{Decision: imeDecision(t, a), Grant: p.Grant}
	if _, err := a.SaveIME(t.Context(), cmd); !errors.Is(err, ErrInvalid) {
		t.Fatal("普通保存可套用重建预览", err)
	}
	cmd.Rebuild = true
	r, err := a.SaveIME(t.Context(), cmd)
	if err != nil || r.Version != base+1 {
		t.Fatal("未按当前修订另存重建", err)
	}
	if same, err := a.SaveIME(t.Context(), cmd); err != nil || same != r {
		t.Fatal("丢回执重交多存了一版")
	}
	return r
}

func TestIMERebuildAfterRestart(t *testing.T) {
	root := t.TempDir()
	a := openApp(t, root)
	first, saved, rows := imeRestricted(t, a)
	a.Stop()
	closeApp(t, a)
	// 最新版正文还可能丢失，只有独立清单可用于核对当前修订。
	original := filepath.Join(root, "private", "ime", "version-"+saved.Grant)
	if err := os.Rename(original, filepath.Join(root, "detached")); err != nil {
		t.Fatal(err)
	}
	a = openApp(t, root)
	defer closeApp(t, a)
	defer a.Stop()
	v := openVersion(t, a, first)
	if v.Revision != 2 || !slices.Equal(v.Rows, rows) {
		t.Fatal("重启未保留起点和当前修订")
	}
	rebuildIME(t, a, 2, first, v.Rows)
	h, err := a.ListIME(t.Context())
	if err != nil || len(h.Versions) != 3 || !h.Versions[0].Rebuilt || h.Versions[1].Rebuilt || h.Versions[1].Read != "" || h.Versions[2].IMERef != first {
		t.Fatal("重建替换历史或恢复旧读权", err)
	}
	if _, err := os.Stat(original); !os.IsNotExist(err) {
		t.Fatal("重建填补了原本缺失的版本")
	}
	if err := os.Rename(filepath.Join(root, "detached"), original); err != nil {
		t.Fatal(err)
	}
	third := openVersion(t, a, allowVersion(t, a, 3))
	if !slices.Equal(rows, third.Rows) || strings.Contains(third.Table, "仅第二版") || !slices.Equal(openVersion(t, a, first).Rows, rows) {
		t.Fatal("重建更换原行编号、改变排除状态或夹带后续编辑")
	}
	if !strings.Contains(openVersion(t, a, allowVersion(t, a, 2)).Table, "仅第二版") {
		t.Fatal("第二版被覆盖")
	}
}

func TestIMERebuildBlank(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	first, _, rows := imeRestricted(t, a)
	revokeIME(t, a, first.Read)
	rebuildIME(t, a, 2, IMERef{}, []ime.Row{})
	blank := openVersion(t, a, allowVersion(t, a, 3))
	if len(blank.Rows) != 0 || blank.Words+blank.Phrases != 0 {
		t.Fatal("空表带入旧版")
	}
	rebuildIME(t, a, 3, IMERef{}, rows[:1])
	if openVersion(t, a, allowVersion(t, a, 4)).Rows[0].ID == rows[0].ID {
		t.Fatal("从空表手填借用了无读权旧行号")
	}
}

func TestIMERebuildCancelRevokeAndRace(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	first, _, rows := imeRestricted(t, a)
	ctx := t.Context()
	start := func() IMEPrepare {
		return IMEPrepare{Decision: imeDecision(t, a), Base: 2, RebuildFrom: 1, Read: first.Read}
	}
	for _, bad := range []IMEPrepare{
		{Base: 2}, {Base: 2, Read: first.Read}, {Base: 1, RebuildEmpty: true},
		{Base: 2, RebuildFrom: 1}, {Base: 2, RebuildFrom: 2, Read: first.Read},
		{Base: 2, RebuildFrom: 1, Read: first.Read, RebuildEmpty: true}, {Base: 2, Read: first.Read, RebuildEmpty: true},
	} {
		bad.Decision = imeDecision(t, a)
		if _, err := a.PrepareIME(ctx, bad); err == nil {
			t.Fatal("未明确选空表、起点无权或修订过期却能接收")
		}
	}
	p := previewFrom(t, a, start(), rows)
	revokeIME(t, a, p.Grant)
	if _, err := a.SaveIME(ctx, IMESave{Decision: imeDecision(t, a), Grant: p.Grant, Rebuild: true}); err == nil {
		t.Fatal("取消后仍可保存重建")
	}
	p = previewFrom(t, a, start(), rows)
	revokeIME(t, a, first.Read)
	if a.ConfirmDelivery(ctx, p) == nil {
		t.Fatal("来源撤权后交付预览")
	}
	if _, err := a.SaveIME(ctx, IMESave{Decision: imeDecision(t, a), Grant: p.Grant, Rebuild: true}); err == nil {
		t.Fatal("来源撤权后仍可保存重建")
	}
	first = allowVersion(t, a, 1)
	r, err := a.PrepareIME(ctx, start())
	if err != nil {
		t.Fatal(err)
	}
	revokeIME(t, a, first.Read)
	input := bytes.NewBufferString(imeJSON)
	if _, err := a.PreviewIME(ctx, r.ID, input); err == nil || input.Len() != len(imeJSON) {
		t.Fatal("起点被撤销仍接收上传")
	}
	first = allowVersion(t, a, 1)
	old := start()
	p = previewFrom(t, a, old, rows)
	cmd := IMESave{Decision: imeDecision(t, a), Grant: p.Grant, Rebuild: true}
	rebuildIME(t, a, 2, IMERef{}, []ime.Row{})
	if _, err := a.SaveIME(ctx, cmd); err == nil {
		t.Fatal("迟到保存覆盖其他页重建")
	}
	old.Decision = imeDecision(t, a)
	if _, err := a.PrepareIME(ctx, old); !errors.Is(err, ErrConflict) {
		t.Fatal("先看到的修订被重用", err)
	}
	if h, err := a.ListIME(ctx); err != nil || h.Revision != 3 {
		t.Fatal("取消、撤权或抢改额外存版")
	}
}
