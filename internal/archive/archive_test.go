package archive

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func openArchive(t *testing.T, dir string) *Archive {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	d, err := local.OpenData(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Error(err)
		}
	})
	return New(d, policy.New(d))
}

func permit(t *testing.T, a *Archive, action policy.Action, ref Ref, key string) string {
	t.Helper()
	return permitRecord(t, a, action, ref, ref.Scope(), key)
}

func permitRecord(t *testing.T, a *Archive, action policy.Action, ref Ref, record, key string) string {
	t.Helper()
	h, err := a.policy.Head()
	if err != nil {
		t.Fatal(err)
	}
	c := policy.LocalCommand{Action: action, RequestKey: strings.Repeat(key, 32), ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, Source: ref.Source, Collection: ref.Collection, Records: []string{record}}
	r, fresh, err := a.policy.Decide(t.Context(), c)
	if err != nil || !fresh {
		t.Fatal("无法决定", err)
	}
	return r.ID
}

func rescind(t *testing.T, a *Archive, grant, key string) {
	t.Helper()
	h, err := a.policy.Head()
	if err != nil {
		t.Fatal(err)
	}
	c := policy.LocalCommand{Action: policy.Revoke, RequestKey: strings.Repeat(key, 32), ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, Grant: grant}
	if _, fresh, err := a.policy.Decide(t.Context(), c); err != nil || !fresh {
		t.Fatal("撤销失败", err)
	}
}

func request(t *testing.T, a *Archive, in Input, key string) SaveRequest {
	t.Helper()
	ref := mustRef(t, in)
	grant := permitRecord(t, a, policy.Store, ref, ref.StoreScope(in.Location), key)
	root, err := a.Target(t.Context(), grant, in)
	if err != nil {
		t.Fatal("无可用资料库", err)
	}
	return SaveRequest{Input: in, Grant: grant, Root: root}
}

// Windows 上 os.Stat 可能等到比较时才按原路径查询文件身份。
// 从句柄取得当时的身份，并在改名或重导前关闭，避免锁住原件。
func publishedInfo(path string) (os.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	return info, errors.Join(err, f.Close())
}

func TestPublishedInfoDistinguishesReplacement(t *testing.T) {
	name := filepath.Join(t.TempDir(), "原文.md")
	moved := name + ".moved"
	body := []byte("内容相同")
	if err := os.WriteFile(name, body, 0600); err != nil {
		t.Fatal(err)
	}
	before, err := publishedInfo(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(name, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, body, 0600); err != nil {
		t.Fatal(err)
	}
	if replacement, err := os.Stat(name); err != nil || os.SameFile(before, replacement) {
		t.Fatal("把同名新文件当成了已发布的原件", err)
	}
	if original, err := os.Stat(moved); err != nil || !os.SameFile(before, original) {
		t.Fatal("未能认出已改名的原件", err)
	}
}

func TestSaveAndRead(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	in := exampleInput()
	ref := mustRef(t, in)
	var first SaveRequest
	var path string
	var published os.FileInfo
	t.Run("保存不含读权", func(t *testing.T) {
		a := openArchive(t, dir)
		if _, err := a.Target(ctx, "", in); !errors.Is(err, policy.ErrDenied) {
			t.Fatal("越权选择资料库", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "sources")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("无许可先建库")
		}
		first = request(t, a, in, "1")
		result, err := a.Save(ctx, first)
		if err != nil || result.Ref != ref || result.Reused {
			t.Fatal("新建失败", err)
		}
		if detail, err := a.Read(ctx, ref); !errors.Is(err, policy.ErrDenied) || detail.Input.Title != "" {
			t.Fatal("保存后未经同意展示正文")
		}
		read := permit(t, a, policy.Read, ref, "2")
		detail, err := a.Read(ctx, ref)
		if err != nil || detail.Input.Messages[0] != in.Messages[0] || detail.Ref != ref {
			t.Fatal("没有读回原话", err)
		}
		detail.Input.Messages[0].Text = "不能修改证据"
		path = filepath.Join(dir, "sources", detail.Path)
		b, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(b), in.Messages[0].Text) {
			t.Fatal("资料库不能独立阅读", err)
		}
		published, err = publishedInfo(path)
		if err != nil {
			t.Fatal(err)
		}
		rescind(t, a, read, "3")
		if _, err := a.Read(ctx, ref); !errors.Is(err, policy.ErrDenied) {
			t.Fatal("撤销后仍可阅读")
		}
	})
	a := openArchive(t, dir)
	if again, err := a.Save(ctx, first); err != nil || again.Reused || again.Ref != ref {
		t.Fatal("丢回执重试改变了初次结果", err)
	}
	in.Location = "后续合成批次 · 4"
	second := request(t, a, in, "4")
	r, err := a.Save(ctx, second)
	if err != nil || !r.Reused || r.Ref != ref {
		t.Fatal("原样重导没有精确复用", err)
	}
	if fi, err := os.Stat(path); err != nil || !os.SameFile(fi, published) {
		t.Fatal("原样重导重新生成了文件")
	}
	permit(t, a, policy.Read, ref, "5")
	got, err := a.Read(ctx, ref)
	if err != nil || got.Input.Messages[0].Text != in.Messages[0].Text || got.Input.Location != first.Input.Location {
		t.Fatal("原话或初次位置被改写")
	}
	if names, err := a.data.SnapshotIDs("writes"); err != nil || len(names) != 1 {
		t.Fatal("多次登记相同目标")
	}
}

func TestSaveBoundToGrantAndRoot(t *testing.T) {
	dir := t.TempDir()
	a := openArchive(t, dir)
	r := request(t, a, exampleInput(), "1")
	for _, change := range []func(*SaveRequest){
		func(x *SaveRequest) { x.Input.Messages[1].Text += "修改" },
		func(x *SaveRequest) { x.Root = strings.Repeat("1", 64) },
		func(x *SaveRequest) { x.Grant = "other" },
	} {
		v := r
		v.Input = exampleInput()
		change(&v)
		if _, err := a.Save(t.Context(), v); err == nil {
			t.Fatal("接受范围以外的输入")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.Save(ctx, r); !errors.Is(err, context.Canceled) {
		t.Fatal("已取消仍提交", err)
	}
	rescind(t, a, r.Grant, "2")
	if _, err := a.Save(t.Context(), r); !errors.Is(err, policy.ErrDenied) {
		t.Fatal("撤销后仍提交", err)
	}
	if ids, err := a.data.SnapshotIDs("archive"); err != nil || len(ids) != 0 {
		t.Fatal("拒绝后有证据残留")
	}
}

func TestHumanSourceIsProtected(t *testing.T) {
	ctx := t.Context()
	for _, action := range []string{"edit", "delete"} {
		t.Run(action, func(t *testing.T) {
			dir := t.TempDir()
			a := openArchive(t, dir)
			in := exampleInput()
			r, err := a.Save(ctx, request(t, a, in, "1"))
			if err != nil {
				t.Fatal(err)
			}
			permit(t, a, policy.Read, r.Ref, "2")
			detail, err := a.Read(ctx, r.Ref)
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, "sources", detail.Path)
			if action == "edit" {
				err = os.WriteFile(file, []byte("只做人工修订"), 0600)
			} else {
				err = os.Remove(file)
			}
			if err != nil {
				t.Fatal(err)
			}
			if r, err := a.Save(ctx, request(t, a, in, "3")); err != nil || !r.Reused {
				t.Fatal("已完成的归档被当成未完成", err)
			}
			b, err := os.ReadFile(file)
			if action == "edit" && string(b) != "只做人工修订" || action == "delete" && !errors.Is(err, os.ErrNotExist) {
				t.Fatal("未保护人工内容")
			}
			again, err := a.Read(ctx, r.Ref)
			if err != nil || again.Input.Messages[1].Text != in.Messages[1].Text {
				t.Fatal("外改伪造了导入证据")
			}
		})
	}
}

func TestReadMustBindConversation(t *testing.T) {
	a := openArchive(t, t.TempDir())
	in := exampleInput()
	first := mustRef(t, in)
	permit(t, a, policy.Read, first, "1")
	in.Key += "other"
	other := mustRef(t, in)
	other.Version = first.Version
	if _, err := a.Read(t.Context(), other); !errors.Is(err, policy.ErrDenied) {
		t.Fatal("获得了另一个会话的存在性信息", err)
	}
}

func TestRecoveryOfEvidence(t *testing.T) {
	for _, step := range []string{"evidence", "staged", "published"} {
		t.Run(step, func(t *testing.T) {
			dir := t.TempDir()
			ctx := t.Context()
			in := exampleInput()
			ref := mustRef(t, in)
			var published os.FileInfo
			var name string
			t.Run("模拟在私有记录间中断", func(t *testing.T) {
				a := openArchive(t, dir)
				r := request(t, a, in, "1")
				e, err := a.reserve(ctx, r, ref)
				if err != nil {
					t.Fatal(err)
				}
				name = filepath.Join(dir, "sources", e.Write.Path)
				body := markdown(e.Input, e.Ref)
				if step != "evidence" {
					if err := a.stage(ctx, e, e.Ref.store(r.Grant, r.Input.Location), body); err != nil {
						t.Fatal(err)
					}
				}
				if step == "published" {
					unlock, err := a.policy.Acquire(ctx, e.Ref.store(r.Grant, r.Input.Location))
					if err != nil {
						t.Fatal(err)
					}
					s, err := a.destination(r.Root)
					if err != nil {
						unlock()
						t.Fatal(err)
					}
					_, err = s.PublishNew(e.Write, body, r.Grant)
					unlock()
					if err != nil {
						t.Fatal(err)
					}
					published, err = publishedInfo(name)
					if err != nil {
						t.Fatal(err)
					}
				}
				rescind(t, a, r.Grant, "2")
				if _, err := a.publish(ctx, e, e.Ref.store(r.Grant, r.Input.Location), body); !errors.Is(err, policy.ErrDenied) {
					t.Fatal("撤销后仍然发布", err)
				}
				if _, err := os.Stat(name); step != "published" && !errors.Is(err, os.ErrNotExist) {
					t.Fatal("未完成项出现原文")
				}
			})
			a := openArchive(t, dir)
			permit(t, a, policy.Read, ref, "3")
			if _, err := a.Read(ctx, ref); !errors.Is(err, ErrPending) {
				t.Fatal("未完整记账的证据被当成已完成", err)
			}
			in.Location = "另一批 · 5"
			r := request(t, a, in, "4")
			if done, err := a.Save(ctx, r); err != nil || done.Reused != (step == "published") {
				t.Fatal("没有区分续写与仅补原决定映射", err)
			}
			got, err := a.Read(ctx, ref)
			if err != nil || got.Input.Location != exampleInput().Location || got.Input.Messages[0].At != in.Messages[0].At {
				t.Fatal("丢失原始时间或定位", err)
			}
			if after, err := os.Stat(name); err != nil || published != nil && !os.SameFile(after, published) {
				t.Fatal("没有恢复原文件或发生重复发布")
			}
		})
	}
}

func TestUnrelatedFilesAndCorruption(t *testing.T) {
	a := openArchive(t, t.TempDir())
	ctx := t.Context()
	one := exampleInput()
	first := mustRef(t, one)
	before := request(t, a, one, "1")
	ctx2, cancel := context.WithCancel(ctx)
	e, err := a.reserve(ctx2, before, first)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := a.stage(ctx2, e, first.store(before.Grant, before.Input.Location), markdown(one, first)); !errors.Is(err, context.Canceled) {
		t.Fatal("中止后仍可暂存")
	}
	other := exampleInput()
	other.Key = "second"
	if _, err := a.Save(ctx, request(t, a, other, "2")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.data.SaveSnapshot("archive", first.ID, 1, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Save(ctx, before); !errors.Is(err, ErrUnverified) {
		t.Fatal("忽略证据损坏自动重建", err)
	}
	permit(t, a, policy.Read, mustRef(t, other), "3")
	if got, err := a.Read(ctx, mustRef(t, other)); err != nil || got.Input.Key != other.Key {
		t.Fatal("无关项不可用", err)
	}
}

func TestMissingMappingNeverDuplicatesPublishedSource(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	a := openArchive(t, dir)
	r := request(t, a, exampleInput(), "1")
	result, err := a.Save(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	was := filepath.Join(dir, "sources", result.Ref.path())
	moved := filepath.Join(dir, "sources", "人工改名.md")
	if err := os.Rename(was, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "private", "archive", result.Ref.ID), filepath.Join(dir, "prior")); err != nil {
		t.Fatal(err)
	}
	if ok, err := a.Confirmed(ctx, r); !errors.Is(err, ErrUnverified) || ok {
		t.Fatal("映射丢失后允许跳过有回执的项", err)
	}
	for _, cmd := range []SaveRequest{r, request(t, a, exampleInput(), "2")} {
		if _, err := a.Save(ctx, cmd); !errors.Is(err, ErrUnverified) {
			t.Error("丢失映射后被当成首次导入", err)
		}
	}
	if _, err := os.Stat(was); !errors.Is(err, os.ErrNotExist) {
		t.Error("重复创建了原文")
	}
	if _, err := os.Stat(moved); err != nil {
		t.Error("破坏了人工改名的文件")
	}
	if ids, err := a.data.SnapshotIDs("writes"); err != nil || len(ids) != 1 {
		t.Error("分配了第二个操作号", err)
	}
	if ids, err := a.data.SnapshotIDs("archive"); err != nil || len(ids) != 0 {
		t.Error("自动重建了来源映射")
	}
}

func TestArchiveUsesSameDataAndPolicy(t *testing.T) {
	ctx := t.Context()
	one := openArchive(t, t.TempDir())
	dir := t.TempDir()
	two := openArchive(t, dir)
	in := exampleInput()
	ref := mustRef(t, in)
	r := request(t, one, in, "1")
	mixed := New(two.data, one.policy)
	if _, err := mixed.Target(ctx, r.Grant, in); err == nil {
		t.Error("跨数据根指定目标")
	}
	if _, err := os.Stat(filepath.Join(dir, "sources")); !errors.Is(err, os.ErrNotExist) {
		t.Error("用其他数据根权限创建了库")
	}
	other := request(t, two, in, "2")
	r.Root = other.Root
	if _, err := mixed.Save(ctx, r); err == nil {
		t.Error("用另一个数据根的许可保存")
	}
	if _, err := two.Save(ctx, other); err != nil {
		t.Fatal(err)
	}
	permit(t, one, policy.Read, ref, "3")
	if _, err := mixed.Read(ctx, ref); err == nil {
		t.Error("跨数据根读取")
	}
}

func TestFrozenStoreIncludesLocation(t *testing.T) {
	dir := t.TempDir()
	a := openArchive(t, dir)
	r := request(t, a, exampleInput(), "1")
	r.Input.Location = "未在原决定中的文本"
	if _, err := a.Save(t.Context(), r); !errors.Is(err, policy.ErrDenied) {
		t.Error("曾经获准的指纹被用于其他输入位置", err)
	}
	if ids, err := a.data.SnapshotIDs("archive"); err != nil || len(ids) > 0 {
		t.Error("持久化了未确认的输入")
	}
}

func TestConfirmationOnlyForOriginalDecision(t *testing.T) {
	ctx := t.Context()
	a := openArchive(t, t.TempDir())
	r := request(t, a, exampleInput(), "1")
	if got, err := a.Confirmed(ctx, r); err != nil || got {
		t.Fatal("未执行就确认", err)
	}
	result, err := a.Save(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	rescind(t, a, r.Grant, "2")
	if got, err := a.Confirmed(ctx, r); err != nil || !got {
		t.Fatal("撤销篡改既有进度", err)
	}
	if _, err := a.Read(ctx, result.Ref); !errors.Is(err, policy.ErrDenied) {
		t.Fatal("查进度获得了读权")
	}
	other := request(t, a, exampleInput(), "3")
	if got, err := a.Confirmed(ctx, other); err != nil || got {
		t.Fatal("另一份许可冒领原操作", err)
	}
	r.Input.Location = "changed"
	if got, err := a.Confirmed(ctx, r); err != nil || got {
		t.Fatal("未核对当时输入", err)
	}
	r.Input = exampleInput()
	e, err := a.load(ctx, result.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.data.SaveSnapshot("archive", e.Ref.ID, 2, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if got, err := a.Confirmed(ctx, r); !errors.Is(err, ErrUnverified) || got {
		t.Fatal("无有效映射仍确认成功")
	}
}

// 真实发布至文件回执，特意停在归档映射更新前。
func beforeMapping(t *testing.T, a *Archive, r SaveRequest) evidence {
	t.Helper()
	ctx := t.Context()
	ref := mustRef(t, r.Input)
	e, err := a.reserve(ctx, r, ref)
	if err != nil {
		t.Fatal(err)
	}
	want := ref.store(r.Grant, r.Input.Location)
	body := e.body()
	if err := a.stage(ctx, e, want, body); err != nil {
		t.Fatal(err)
	}
	unlock, err := a.acquire(ctx, want)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	s, err := a.destination(r.Root)
	if err != nil {
		t.Fatal(err)
	}
	e.File, err = s.PublishNew(e.Write, body, r.Grant)
	if err != nil {
		t.Fatal(err)
	}
	e.CompletedBy = r.Grant
	return e
}

func TestConfirmAfterFileReceipt(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	var r SaveRequest
	var published evidence
	t.Run("文件回执已落盘", func(t *testing.T) {
		a := openArchive(t, dir)
		r = request(t, a, exampleInput(), "1")
		published = beforeMapping(t, a, r)
	})
	a := openArchive(t, dir)
	rescind(t, a, r.Grant, "2")
	other := request(t, a, r.Input, "3")
	if ok, err := a.Confirmed(ctx, other); err != nil || ok {
		t.Fatal("其他决定冒领了已发布的文件", err)
	}
	path := filepath.Join(dir, "sources", published.Write.Path)
	if err := os.WriteFile(path, []byte("我的批注"), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if ok, err := a.Confirmed(ctx, r); err != nil || !ok {
			t.Fatal("不能用原决定补齐归档映射", err)
		}
	}
	if _, err := a.Read(ctx, published.Ref); !errors.Is(err, policy.ErrDenied) {
		t.Fatal("补记不能带来阅读许可")
	}
	permit(t, a, policy.Read, published.Ref, "4")
	if got, err := a.Read(ctx, published.Ref); err != nil || got.Ref != published.Ref {
		t.Fatal("补记后仍不可读", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "我的批注" {
		t.Fatal("补记时错误重写原文", err)
	}
}

func TestConfirmationRequiresCorrectDigest(t *testing.T) {
	for _, change := range []string{"none", "digest", "identity"} {
		t.Run(change, func(t *testing.T) {
			a := openArchive(t, t.TempDir())
			r := request(t, a, exampleInput(), "1")
			e := beforeMapping(t, a, r)
			switch change {
			case "digest":
				e.File.Digest = strings.Repeat("b", 64)
			case "identity":
				e.File.Identity = strings.Repeat("e", 64)
			}
			if err := a.persist(e, 1); err != nil {
				t.Fatal(err)
			}
			got, err := a.Confirmed(t.Context(), r)
			if change == "none" {
				if err != nil || !got {
					t.Fatal("真实基线被拒绝", err)
				}
			} else if !errors.Is(err, ErrUnverified) || got {
				t.Fatal("错误的文件基线被当成已归档", err)
			}
		})
	}
}

func TestConfirmationRequiresPublication(t *testing.T) {
	a := openArchive(t, t.TempDir())
	r := request(t, a, exampleInput(), "1")
	ref := mustRef(t, r.Input)
	e, err := a.reserve(t.Context(), r, ref)
	if err != nil {
		t.Fatal(err)
	}
	e.CompletedBy = r.Grant
	e.File = local.Baseline{Identity: strings.Repeat("e", 64), Digest: fingerprint(markdown(r.Input, ref))}
	if err := a.persist(e, 1); err != nil {
		t.Fatal(err)
	}
	if got, err := a.Confirmed(t.Context(), r); !errors.Is(err, ErrUnverified) || got {
		t.Fatal("缺少发布回执依然确认成功", err)
	}
	if _, err := a.Save(t.Context(), r); !errors.Is(err, ErrUnverified) {
		t.Fatal("虚构的映射被重复使用", err)
	}
}

func TestOrphanReceiptCannotChangeOwner(t *testing.T) {
	for _, mode := range []string{"reimport", "edit", "wrong-grant"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			ctx := t.Context()
			a := openArchive(t, dir)
			r := request(t, a, exampleInput(), "1")
			e := beforeMapping(t, a, r)
			rescind(t, a, r.Grant, "2")
			second := request(t, a, r.Input, "3")
			if mode == "wrong-grant" {
				e.CompletedBy = second.Grant
				if err := a.persist(e, 1); err != nil {
					t.Fatal(err)
				}
				if ok, err := a.Confirmed(ctx, second); ok || !errors.Is(err, ErrUnverified) {
					t.Fatal("基线匹配但发布决定不符", err)
				}
				if _, err := a.Save(ctx, second); !errors.Is(err, ErrUnverified) {
					t.Fatal("错配的映射被复用", err)
				}
				return
			}
			path := filepath.Join(dir, "sources", e.Write.Path)
			if mode == "edit" {
				if err := os.WriteFile(path, []byte("人工批注"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			result, err := a.Save(ctx, second)
			if err != nil || !result.Reused {
				t.Fatal("后来的保存决定接管了既有文件", err)
			}
			if ok, err := a.Confirmed(ctx, r); !ok || err != nil {
				t.Fatal("原决定失去回执", err)
			}
			if ok, err := a.Confirmed(ctx, second); ok || err != nil {
				t.Fatal("新决定冒领回执", err)
			}
			if mode == "edit" {
				if got, err := os.ReadFile(path); err != nil || string(got) != "人工批注" {
					t.Fatal("补记时改动了原文", err)
				}
			}
		})
	}
}

func TestMissingStagingNeedsVerification(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	a := openArchive(t, dir)
	r := request(t, a, exampleInput(), "1")
	ref := mustRef(t, r.Input)
	e, err := a.reserve(ctx, r, ref)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.stage(ctx, e, ref.store(r.Grant, r.Input.Location), markdown(r.Input, ref)); err != nil {
		t.Fatal(err)
	}
	if ok, err := a.Confirmed(ctx, r); err != nil || ok {
		t.Fatal("尚在暂存时未正确识别", err)
	}
	area := filepath.Join(dir, "private", "staging")
	files, err := os.ReadDir(area)
	if err != nil || len(files) != 1 {
		t.Fatal("没有准确定位暂存", err)
	}
	target := filepath.Join(dir, "sources", e.Write.Path)
	if err := os.Rename(filepath.Join(area, files[0].Name()), target); err != nil {
		t.Fatal(err)
	}
	if ok, err := a.Confirmed(ctx, r); !errors.Is(err, ErrPending) || ok {
		t.Fatal("改名后未确认不能直接取消或认领成功", err)
	}
	if result, err := a.Save(ctx, r); err != nil || result.Reused {
		t.Fatal("许可仍在时未能核对现场", err)
	}
	if ok, err := a.Confirmed(ctx, r); err != nil || !ok {
		t.Fatal("补记完成仍不能确认", err)
	}
}
