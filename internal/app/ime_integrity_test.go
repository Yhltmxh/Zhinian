package app

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func TestIMEOnlyLatestApproval(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	first := prepareIME(t, a, "1")
	second := prepareIME(t, a, "2")
	p, err := a.Permissions()
	if err != nil || len(p.Grants) != 1 || p.Grants[0].ID != second {
		t.Fatal("已放弃的接收仍可见")
	}
	src := strings.NewReader(imeJSON)
	if _, err := a.PreviewIME(t.Context(), first, src); err == nil || src.Len() != len(imeJSON) {
		t.Fatal("已放弃的接收仍读正文")
	}
}

func TestIMERolledBackIndex(t *testing.T) {
	for _, mode := range []string{"catalog", "both-unread", "both-revoked"} {
		t.Run(mode, func(t *testing.T) { testIMEIndexSwap(t, mode) })
	}
}

func testIMEIndexSwap(t *testing.T, mode string) {
	root := t.TempDir()
	a := openApp(t, root)
	saveRows(t, a, IMERef{}, syntheticRows())
	ref := allowVersion(t, a, 1)
	file := filepath.Join(root, "private", "ime", "catalog", "1.json")
	marks, err := a.data.SnapshotIDsWithPrefix("identity", "ime")
	if err != nil || len(marks) == 0 {
		t.Fatal("没有版本独立记录")
	}
	oldMarks := map[string][]byte{}
	for _, id := range marks {
		name := filepath.Join(root, "private", "identity", id, "1.json")
		oldMarks[name], err = os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
	}
	old, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	saveRows(t, a, ref, openVersion(t, a, ref).Rows)
	if mode == "both-revoked" {
		newer := allowVersion(t, a, 2)
		revokeIME(t, a, newer.Read)
	}
	a.Stop()
	closeApp(t, a)
	if mode == "both-revoked" {
		// 原位置连新版标记也缺失时，仍须由已撤销的阅读决定独立发现回退。
		if err := os.Rename(filepath.Join(root, "private", "identity", imeMarkID(3)), filepath.Join(root, "detached")); err != nil {
			t.Fatal(err)
		}
	}
	if mode != "catalog" {
		for marker, oldMark := range oldMarks {
			if err := os.WriteFile(marker, oldMark, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.WriteFile(file, old, 0600); err != nil {
		t.Fatal(err)
	}
	a = openApp(t, root)
	defer closeApp(t, a)
	defer a.Stop()
	// 单看目录两代仍相邻，业务修订却已回退。旧版和新回执都必须留在原处。
	if s, err := a.data.ReadSnapshot("ime", "catalog"); err != nil || s.Revision != 2 {
		t.Fatal("未复现有效旧快照")
	}
	if _, err := a.ListIME(t.Context()); !errors.Is(err, ErrStorage) {
		t.Fatal("旧清单冒充最新修订", err)
	}
	if _, err := a.PrepareIME(t.Context(), IMEPrepare{Decision: imeDecision(t, a), Base: 1, Read: ref.Read}); !errors.Is(err, ErrStorage) {
		t.Fatal("可再次发布第 2 版", err)
	}
}

type imeCancelAfterFile struct {
	context.Context
	root  string
	delay bool
}

func (c imeCancelAfterFile) Err() error {
	names, err := os.ReadDir(filepath.Join(c.root, "private", "ime"))
	if err == nil {
		for _, n := range names {
			if strings.HasPrefix(n.Name(), "version-") {
				if c.delay {
					time.Sleep(5 * time.Second)
					return nil
				}
				return context.Canceled
			}
		}
	}
	return c.Context.Err()
}

func TestIMEInterruptedBeforeReceipt(t *testing.T) {
	root := t.TempDir()
	a := openApp(t, root)
	p := previewRows(t, a, IMERef{}, syntheticRows())
	c := IMESave{Decision: imeDecision(t, a), Grant: p.Grant}
	if _, err := a.SaveIME(imeCancelAfterFile{Context: t.Context(), root: root}, c); !errors.Is(err, context.Canceled) {
		t.Fatal("写正文后取消仍提交目录", err)
	}
	a.Stop()
	closeApp(t, a)
	a = openApp(t, root)
	defer closeApp(t, a)
	defer a.Stop()
	if h, err := a.ListIME(t.Context()); err != nil || h.Revision != 0 {
		t.Fatal("重启后未发布内容成了首版", err)
	}
	if _, err := a.AllowIMERead(t.Context(), IMERead{Decision: imeDecision(t, a), Version: 1}); err == nil {
		t.Fatal("未发布内容可获读权")
	}
	r := saveRows(t, a, IMERef{}, syntheticRows())
	if r.Version != 1 {
		t.Fatal("失败后不能重新确认保存")
	}
	ids, err := a.data.SnapshotIDsWithPrefix("ime", "version-")
	if err != nil || len(ids) != 2 {
		t.Fatal("未保留未引用文件", err)
	}
}

func TestIMEExpiredBeforeReceipt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root := t.TempDir()
		a := openApp(t, root)
		defer closeApp(t, a)
		defer a.Stop()
		p := previewRows(t, a, IMERef{}, syntheticRows())
		// 缩短应用层记录的时限，让提交锁内的文件同步恰好跨过截止点。
		a.imeDraft.until = time.Now().Add(5 * time.Second)
		cmd := IMESave{Decision: imeDecision(t, a), Grant: p.Grant}
		slow := imeCancelAfterFile{Context: t.Context(), root: root, delay: true}
		if _, err := a.SaveIME(slow, cmd); !errors.Is(err, ErrExpired) {
			t.Fatal("交接前已过期", err)
		}
		if h, err := a.ListIME(t.Context()); err != nil || h.Revision != 0 {
			t.Fatal("到期后目录推进")
		}
	})
}

func TestIMEInterruptedAfterCatalog(t *testing.T) {
	root := t.TempDir()
	a := openApp(t, root)
	saveRows(t, a, IMERef{}, syntheticRows())
	q := allowVersion(t, a, 1)
	file := filepath.Join(root, "private", "identity", imeMarkID(3))
	saveRows(t, a, q, openVersion(t, a, q).Rows)
	a.Stop()
	closeApp(t, a)
	// 模拟第二版清单已落盘，对应标记尚未推进。
	if err := os.Rename(file, filepath.Join(root, "held-marker")); err != nil {
		t.Fatal(err)
	}
	a = openApp(t, root)
	defer closeApp(t, a)
	defer a.Stop()
	if h, err := a.ListIME(t.Context()); err != nil || h.Revision != 2 {
		t.Fatal("未识别已发布的清单", err)
	}
	next := allowVersion(t, a, 2)
	if r := saveRows(t, a, next, openVersion(t, a, next).Rows); r.Version != 3 {
		t.Fatal("未补齐中断标记")
	}
	if mark, err := a.data.ReadSnapshot("identity", imeMarkID(4)); err != nil || mark.Revision != 1 {
		t.Fatal("标记与目录不符")
	}
}

// 单独改变业务格式，保持外层两代、授权与摘要有效。
func TestIMEUnknownFormatOnly(t *testing.T) {
	t.Run("index", func(t *testing.T) {
		a := openApp(t, t.TempDir())
		defer closeApp(t, a)
		defer a.Stop()
		prepareIME(t, a, "a")
		if _, err := a.data.SaveSnapshot("ime", "catalog", 0, []byte(`{"schema":2,"entries":[]}`)); err != nil {
			t.Fatal(err)
		}
		if _, err := a.ListIME(t.Context()); !errors.Is(err, ErrStorage) {
			t.Fatal("目录接受未知格式", err)
		}
	})
	t.Run("version", func(t *testing.T) {
		a := openApp(t, t.TempDir())
		defer closeApp(t, a)
		defer a.Stop()
		ctx := t.Context()
		p := previewRows(t, a, IMERef{}, syntheticRows())
		cmd := IMESave{Decision: imeDecision(t, a), Grant: p.Grant}
		body, err := json.Marshal(imeFile{Schema: 2, Command: cmd, Version: 1, Rows: a.imeDraft.rows})
		if err != nil {
			t.Fatal(err)
		}
		b, err := a.imeBook(ctx)
		if err != nil {
			t.Fatal(err)
		}
		c := cmd.approval(1, checksum(body))
		r, _, err := a.policy.Decide(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		release, err := a.policy.AcquireStore(ctx, r.ID, c)
		if err != nil {
			t.Fatal(err)
		}
		err = a.publishIME(ctx, b, imeEntry{Command: cmd, Store: r.ID, Record: c.Records[0], Saved: time.Now().UTC()}, body, p.Expires)
		release()
		if err != nil {
			t.Fatal(err)
		}
		q := allowVersion(t, a, 1)
		if v, err := a.OpenIME(ctx, q); !errors.Is(err, ErrStorage) || v.Rows != nil {
			t.Fatal("文件接受未知格式", err)
		}
	})
}

func TestIMESourceChangedDuringPreview(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	saved := saveRows(t, a, IMERef{}, syntheticRows())
	q := allowVersion(t, a, 1)
	opened := openVersion(t, a, q)
	p := previewRows(t, a, q, opened.Rows)
	if _, err := a.data.SaveSnapshot("ime", "version-"+saved.Grant, 1, []byte(`{"schema":2}`)); err != nil {
		t.Fatal(err)
	}
	for _, v := range []any{p, opened} {
		if a.ConfirmDelivery(t.Context(), v) == nil {
			t.Errorf("%T 交付前未核实编辑来源", v)
		}
	}
	if _, err := a.SaveIME(t.Context(), IMESave{Decision: imeDecision(t, a), Grant: p.Grant}); !errors.Is(err, ErrStorage) {
		t.Fatal("外改后仍可保存", err)
	}
	if v, err := a.OpenIME(t.Context(), q); !errors.Is(err, ErrStorage) || v.Rows != nil {
		t.Fatal("未知格式给出正文", err)
	}
	revokeIME(t, a, q.Read)
	if _, err := a.OpenIME(t.Context(), q); !errors.Is(err, ErrDenied) {
		t.Fatal("先读失权内容再报损坏", err)
	}
}

func TestIMEDamagedHistory(t *testing.T) {
	for _, mode := range []string{"missing", "damaged", "unknown", "unknown-body"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			a := openApp(t, root)
			saved := saveRows(t, a, IMERef{}, syntheticRows())
			q := allowVersion(t, a, 1)
			two := saveRows(t, a, q, openVersion(t, a, q).Rows)
			q2 := allowVersion(t, a, 2)
			switch mode {
			case "missing":
				if err := os.Rename(filepath.Join(root, "private", "ime"), filepath.Join(root, "private", "kept")); err != nil {
					t.Fatal(err)
				}
			case "damaged":
				if err := os.WriteFile(filepath.Join(root, "private", "ime", "catalog", "1.json"), []byte("bad"), 0600); err != nil {
					t.Fatal(err)
				}
			case "unknown":
				if _, err := a.data.SaveSnapshot("ime", "catalog", 3, []byte(`{"schema":9,"entries":[]}`)); err != nil {
					t.Fatal(err)
				}
			case "unknown-body":
				if _, err := a.data.SaveSnapshot("ime", "version-"+two.Grant, 1, []byte(`{"schema":9}`)); err != nil {
					t.Fatal(err)
				}
			}
			a.Stop()
			closeApp(t, a)
			a = openApp(t, root)
			defer closeApp(t, a)
			defer a.Stop()
			h, err := a.ListIME(t.Context())
			if mode == "unknown-body" {
				if err != nil || h.Revision != 2 {
					t.Fatal("坏一版影响独立清单", err)
				}
				if opened, err := a.OpenIME(t.Context(), q2); !errors.Is(err, ErrStorage) || opened.Rows != nil {
					t.Fatal("未知版本当作空表", err)
				}
				openVersion(t, a, q)
			} else if !errors.Is(err, ErrStorage) {
				t.Fatal("清单损坏当作首次", err)
			}
			if _, err := a.PrepareIME(t.Context(), IMEPrepare{Decision: imeDecision(t, a)}); err == nil {
				t.Fatal("未核实修订可覆盖")
			}
			if saved.Version != 1 {
				t.Fatal("首版丢失")
			}
			if _, err := a.Jobs(); err != nil {
				t.Fatal("词表异常影响原任务", err)
			}
		})
	}
}

func TestIMEShutDown(t *testing.T) {
	dir := t.TempDir()
	a := openApp(t, dir)
	p := previewRows(t, a, IMERef{}, syntheticRows())
	c := IMESave{Decision: imeDecision(t, a), Grant: p.Grant}
	a.Stop()
	if a.imeDraft != nil {
		t.Fatal("停服仍持有临时词条")
	}
	closeApp(t, a)
	a = openApp(t, dir)
	defer closeApp(t, a)
	defer a.Stop()
	if _, err := a.SaveIME(t.Context(), c); err == nil {
		t.Fatal("重启可复用临时选择")
	}
	if _, err := a.PreviewIME(t.Context(), p.Grant, strings.NewReader(imeJSON)); err == nil {
		t.Fatal("重启可复用接收")
	}
}

// 两次实际组包并解压，确认不含词表正文、许可、撤销引用和私有目录。
func TestIMEExcludedFromBackup(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "vault"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "vault", "合成.md"), []byte("核对副本"), 0600); err != nil {
		t.Fatal(err)
	}
	a := openExportApp(t, root, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	saved := saveRows(t, a, IMERef{}, syntheticRows())
	q := allowVersion(t, a, 1)
	_, order := exportOffer(t, a, exportQuery(t, a, q, "first", ""))
	job := finishExport(t, a, order)
	revokeIME(t, a, q.Read)
	ctx := t.Context()
	v, vid := a.location("vault", imeDecision(t, a).ExpectedIdentity)
	if _, err := a.AllowDirectory(ctx, DirectoryCommand{Decision: imeDecision(t, a), Kind: "vault", ID: v.ID}); err != nil {
		t.Fatal(err)
	}
	b, err := a.imeBook(ctx)
	if err != nil {
		t.Fatal(err)
	}
	e := b.index.Entries[0]
	for i, history := range []bool{false, true} {
		scope := policy.BackupScope{Target: strings.Repeat("9", 64), Vault: vid, History: history}
		permit := backupChoice(t, a, []string{"a", "b"}[i], scope)
		var out bytes.Buffer
		z := newBackupZip(&out, "B"+strings.Repeat("7", 64), time.Now().UTC(), scope)
		if _, err := a.collectBackup(ctx, permit, z); err != nil {
			t.Fatal(err)
		}
		if err := z.finish(); err != nil {
			t.Fatal(err)
		}
		files := readBackupPackage(t, out.Bytes())
		if string(files["vault/合成.md"]) != "核对副本" || history != (files["records/policy.json"] != nil) {
			t.Fatal("对照材料或历史范围不符")
		}
		for name, body := range files {
			for _, secret := range []string{"知年测试短语", "排除也保留", "zhi nian", e.Record, saved.Grant, q.Read, e.Command.Grant, e.Command.RequestKey, order.RequestKey, order.Ticket, order.Target, job.ID, imeTasks, imeIntents, imeProofs, imeHolds, `"ime"`, "ime/"} {
				if strings.Contains(name, secret) || bytes.Contains(body, []byte(secret)) {
					t.Fatal("已有手动备份混入词表内容或许可")
				}
			}
		}
	}
}
