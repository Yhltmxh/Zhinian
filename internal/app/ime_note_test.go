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

const dictionaryNote = "---\ntitle: 重庆银行接口联调\ntags:\n  - PostgreSQL\n  - 内部样本\naliases: [别名标识]\n---\n# 正文标题\n\n这段正文和 #正文标记 不参与挑词。\n"

type noteCase struct {
	a                  *App
	data, target, file string
	base               IMERef
	note               IMENote
}

func noteFixture(t *testing.T) noteCase {
	t.Helper()
	a, data, target := exportFixture(t)
	return attachDictionaryNote(t, a, data, target, t.TempDir(), dictionaryNote)
}

func attachDictionaryNote(t *testing.T, a *App, data, target, dir, content string) noteCase {
	t.Helper()
	first := []ime.Row{{ID: strings.Repeat("1", 32), Kind: "phrase", Text: "知年评估", Code: "znpg", Selected: true}}
	saveRows(t, a, IMERef{}, first)
	ref := allowVersion(t, a, 1)
	file := filepath.Join(dir, "合成编号.md")
	if os.WriteFile(file, []byte(content), 0600) != nil || os.WriteFile(filepath.Join(dir, "其他.md"), []byte("---\ntitle: 其他标记\n---"), 0600) != nil {
		t.Fatal("准备合成笔记失败")
	}
	if _, err := a.data.OpenVault(dir); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	loc, err := a.Directories(ctx)
	if err != nil || loc.Vault.ID == "" {
		t.Fatal(err)
	}
	q := IMENoteList{ID: loc.Vault.ID, Read: ref.Read}
	if v, err := a.ListIMENotes(ctx, q); err == nil || len(v.Items) > 0 {
		t.Fatal("用词表读权读取了主库")
	}
	r, err := a.AllowDirectory(ctx, DirectoryCommand{Decision: imeDecision(t, a), Kind: "vault", ID: q.ID})
	if err != nil {
		t.Fatal(err)
	}
	q.Read = r.ID
	list, err := a.ListIMENotes(ctx, q)
	if err != nil || len(list.Items) != 2 || a.ConfirmDelivery(ctx, list) != nil {
		t.Fatal("未能按权列选择", err)
	}
	ensureOmitted(t, list, "内部样本", "重庆银行", "其他标记", "正文", "别名")
	for _, item := range list.Items {
		if item.Path == "合成编号.md" {
			return noteCase{a, data, target, file, ref, IMENote{Note: item.ID, Read: r.ID}}
		}
	}
	t.Fatal("缺笔记选择号")
	return noteCase{}
}

func ensureOmitted(t *testing.T, value any, forbidden ...string) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range forbidden {
		if strings.Contains(string(raw), s) {
			t.Fatal("响应含未授权内容")
		}
	}
}

func (f noteCase) choose(t *testing.T) IMEMaterials {
	t.Helper()
	ctx := t.Context()
	v, err := f.a.IMENoteFields(ctx, f.note)
	if err != nil || len(v.Fields) != 3 || v.Fields[0].Text != "重庆银行接口联调" || v.Fields[1].Text != "PostgreSQL" || v.Fields[2].Text != "内部样本" || f.a.ConfirmDelivery(ctx, v) != nil {
		t.Fatal("未正确展示可选项", err)
	}
	ensureOmitted(t, v, "其他标记", "正文", "别名", "合成编号", "znpg")
	q := IMEMaterials{IMENote: f.note}
	for _, field := range v.Fields[:2] {
		if field.ID == "" || field.Grant != "" {
			t.Fatal("选择前已有用途或缺少编号")
		}
		grant := IMEFieldPermit{IMENote: f.note, Field: field.ID, Decision: imeDecision(t, f.a)}
		r, err := f.a.AllowIMEField(ctx, grant)
		if err != nil {
			t.Fatal("未能单独授权", err)
		}
		if again, err := f.a.AllowIMEField(ctx, grant); err != nil || again != r {
			t.Fatal("同键重复授权", err)
		}
		q.Fields = append(q.Fields, IMEFieldRef{ID: field.ID, Grant: r.ID})
	}
	if f.a.ConfirmDelivery(ctx, v) == nil {
		t.Fatal("修订改变后仍移交旧字段")
	}
	return q
}

func TestIMENotePreview(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	q := f.choose(t)
	both, err := a.PreviewIMENote(ctx, q)
	if err != nil || len(both.Fields) != 2 || both.Fields[0].Text != "重庆银行接口联调" || both.Fields[1].Text != "PostgreSQL" || a.ConfirmDelivery(ctx, both) != nil {
		t.Fatal("未按选择预览", err)
	}
	ensureOmitted(t, both, "其他标记", "正文", "别名", "合成编号", "znpg", "内部样本")
	tag := q.Fields[1]
	q.Fields[1] = q.Fields[0]
	if a.ConfirmDelivery(ctx, both) != nil {
		t.Fatal("调用方修改了已冻结的选择")
	}
	for _, bad := range [][]IMEFieldRef{nil, q.Fields, {{ID: tag.ID, Grant: q.Fields[0].Grant}}, {{ID: tag.ID, Grant: f.note.Read}}, {{ID: strings.Repeat("9", 64), Grant: tag.Grant}}} {
		v, err := a.PreviewIMENote(ctx, IMEMaterials{IMENote: f.note, Fields: bad})
		if err == nil || len(v.Fields) != 0 {
			t.Fatal("接受伪造或重复引用")
		}
	}
	q.Fields = q.Fields[:1]
	one, err := a.PreviewIMENote(ctx, q)
	if err != nil || len(one.Fields) != 1 || one.Fields[0].Text != "重庆银行接口联调" {
		t.Fatal("未排除取消勾选的标签", err)
	}
	ensureOmitted(t, one, "内部样本", "PostgreSQL", "正文", "别名")
	if v, err := a.AllowIMEField(ctx, IMEFieldPermit{IMENote: f.note, Decision: imeDecision(t, a), Field: strings.Repeat("0", 64)}); err == nil || v.ID != "" {
		t.Fatal("允许伪造出处")
	}
	b, err := os.ReadFile(f.file)
	if err != nil || string(b) != dictionaryNote || openVersion(t, a, f.base).Revision != 1 {
		t.Fatal("预览改变原文件或词表")
	}
	expectEmptyIME(t, f.target)
	for _, area := range []string{"policy", "library", "results", "ime-reviews"} {
		ids, err := a.data.SnapshotIDs(area)
		if err != nil || (area == "results" || area == "ime-reviews") && len(ids) != 0 {
			t.Fatal("预览生成了候选或无法核对", err)
		}
		for _, id := range ids {
			snap, err := a.data.ReadSnapshot(area, id)
			if err != nil {
				t.Fatal(err)
			}
			ensureOmitted(t, string(snap.Body), "内部样本", "重庆银行", "PostgreSQL", "正文", "别名", "znpg")
		}
	}
}

func TestIMENoteChangeInvalidatesDelivery(t *testing.T) {
	for _, cause := range []string{"field", "vault", "body", "moved", "replaced", "unavailable"} {
		t.Run(cause, func(t *testing.T) {
			f := noteFixture(t)
			q := f.choose(t)
			a, ctx := f.a, t.Context()
			v, err := a.PreviewIMENote(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			switch cause {
			case "field":
				revokeIME(t, a, q.Fields[1].Grant)
			case "vault":
				revokeIME(t, a, q.Read)
			case "body":
				err = os.WriteFile(f.file, []byte(dictionaryNote+"改正文"), 0600)
			case "moved":
				err = os.Rename(f.file, f.file+".new.md")
			case "replaced":
				if err = os.Rename(f.file, f.file+".old"); err == nil {
					err = os.WriteFile(f.file, []byte(dictionaryNote), 0600)
				}
			case "unavailable":
				err = os.Remove(f.file)
			}
			if err != nil {
				t.Fatal(err)
			}
			if a.ConfirmDelivery(ctx, v) == nil {
				t.Fatal("旧响应交接没有复核原件和许可")
			}
			if next, err := a.PreviewIMENote(ctx, q); err == nil || len(next.Fields) != 0 || cause == "field" && !errors.Is(err, ErrDenied) {
				t.Fatal("旧选择仍有效或无明确拒绝", err)
			}
			if cause == "field" {
				q.Fields = q.Fields[:1]
				if current, err := a.PreviewIMENote(ctx, q); err != nil || len(current.Fields) != 1 {
					t.Fatal("独立的标题用途也被撤回")
				}
			}
			expectEmptyIME(t, f.target)
			if openVersion(t, a, f.base).Revision != 1 {
				t.Fatal("手填版受影响")
			}
		})
	}
}

func TestIMENoteStaleDelivery(t *testing.T) {
	for _, cause := range []string{"field", "body", "moved", "mutated"} {
		t.Run(cause, func(t *testing.T) {
			f := noteFixture(t)
			q := f.choose(t)
			a, ctx := f.a, t.Context()
			v, err := a.PreviewIMENote(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			switch cause {
			case "field":
				revokeIME(t, a, q.Fields[1].Grant)
				v.Head, err = a.policy.Head()
			case "body", "moved":
				if cause == "body" {
					err = os.WriteFile(f.file, []byte(dictionaryNote+"变更"), 0600)
				} else {
					err = os.Rename(f.file, f.file+".old")
				}
				if err != nil || a.ConfirmDelivery(ctx, v) == nil {
					t.Fatal("未发现原件变化", err)
				}
				if cause == "body" {
					err = os.WriteFile(f.file, []byte(dictionaryNote), 0600)
				} else {
					err = os.Rename(f.file+".old", f.file)
				}
				if _, e := a.PreviewIMENote(ctx, q); e == nil {
					t.Error("已失效的选择在恢复字节后复活")
				}
			case "mutated":
				v.Fields[0].Text = "未经读权核对"
			}
			if err != nil || a.ConfirmDelivery(ctx, v) == nil {
				t.Fatal("交付了过期或被替换的预览", err)
			}
		})
	}
}

func TestIMENoteBackupGate(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "合成编号.md")
	if err := os.WriteFile(path, []byte(dictionaryNote), 0600); err != nil {
		t.Fatal(err)
	}
	a := openBackupApp(t, t.TempDir(), root, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	c := chooseBackup(t, a, "1", "2")
	panel := panelForTest(t, a)
	ctx := t.Context()
	q := IMENoteList{ID: panel.Vault.ID, Read: panel.Vault.Grant}
	list, err := a.ListIMENotes(ctx, q)
	if err != nil || len(list.Items) != 1 {
		t.Fatal(err)
	}
	entry := IMENote{Note: list.Items[0].ID, Read: q.Read}
	v, err := a.IMENoteFields(ctx, entry)
	if err != nil {
		t.Fatal(err)
	}
	backupOnce(t, a, c)
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.IMENoteFields(ctx, entry); !errors.Is(err, ErrBackingUp) {
		t.Error("备份签收后仍检查失联", err)
	}
	if err := a.ConfirmDelivery(ctx, v); !errors.Is(err, ErrBackingUp) {
		t.Error("备份期间仍执行交付扫描", err)
	}
}
