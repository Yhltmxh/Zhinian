package archive

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func chatInput() Input {
	in := exampleInput()
	in.Source, in.Collection = "chatgpt", "set-3"
	return in
}

func saveVersion(t *testing.T, a *Archive, in Input, key string) (Ref, SaveRequest) {
	t.Helper()
	r := request(t, a, in, key)
	written, err := a.Save(t.Context(), r)
	if err != nil || written.Reused || written.Ref != mustRef(t, in) {
		t.Fatal("无法另存本版", err)
	}
	if ok, err := a.Confirmed(t.Context(), r); !ok || err != nil {
		t.Fatal("未确认本次证据", err)
	}
	return written.Ref, r
}

func TestVersionReplayAndEdits(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	first := chatInput()
	more := extend(first, "新附的合成文字")
	edit := extend(first, "修改过的回复")
	later := extend(first, "修改过的回复")
	later.Messages = append(later.Messages, Message{Key: "later", Parent: "new", Position: 4, Role: "assistant", Text: "尾部文字"})
	versions := []Input{first, more, edit, later}
	var refs []Ref
	var files []string
	original := filepath.Join(dir, "sources", mustRef(t, first).path())
	t.Run("保存与逐版授权", func(t *testing.T) {
		a := openArchive(t, dir)
		for i, in := range versions {
			ref, _ := saveVersion(t, a, in, string("1234"[i]))
			refs = append(refs, ref)
			if _, err := a.Read(ctx, ref); !errors.Is(err, policy.ErrDenied) {
				t.Fatal("读权延伸到新证据")
			}
			permit(t, a, policy.Read, ref, string("5678"[i]))
			detail, err := a.Read(ctx, ref)
			if err != nil || !reflect.DeepEqual(detail.Input, in) || slices.Contains(files, detail.Path) {
				t.Fatal("读取或定位错误", err)
			}
			files = append(files, detail.Path)
			if i == 0 {
				if err := os.WriteFile(original, []byte("人工批注"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if i > 0 {
				b, err := os.ReadFile(filepath.Join(dir, "sources", detail.Path))
				if err != nil || bytes.Contains(b, []byte("请检查配置")) || !bytes.Contains(b, []byte(in.Messages[len(in.Messages)-1].Text)) || !bytes.Contains(b, []byte(ref.Version)) {
					t.Fatal("增量文件未只列新原话，或缺少版本线索", err)
				}
				if !bytes.Contains(b, []byte("对话.md")) || !bytes.Contains(b, []byte(refs[0].Version)) ||
					bytes.Index(b, []byte(in.Messages[len(in.Messages)-1].Text)) > bytes.Index(b, []byte("沿用原话")) {
					t.Fatal("新增原话应先于复用索引，首版须可定位")
				}
				if i == 2 && !bytes.Contains(b, []byte("待核对")) {
					t.Fatal("没有标明修改先后待核对")
				}
			}
		}
	})
	a := openArchive(t, dir)
	for i, ref := range refs {
		d, err := a.Read(ctx, ref)
		if err != nil || d.Path != files[i] || !reflect.DeepEqual(d.Input, versions[i]) {
			t.Fatalf("第 %d 个版本重启后覆写或不可定位 %v", i, err)
		}
	}
	old := first
	old.Location = "更晚上传的旧包"
	got, err := a.Save(ctx, request(t, a, old, "a"))
	if err != nil || !got.Reused || got.Ref != refs[0] {
		t.Fatal("旧包未精确复用", err)
	}
	if text, err := os.ReadFile(original); err != nil || string(text) != "人工批注" {
		t.Fatal("旧版被动过")
	}
	for _, area := range []string{"archive", "writes"} {
		keys, err := a.data.SnapshotIDs(area)
		if err != nil || len(keys) != len(versions) {
			t.Fatal("出现重复版本或操作", err)
		}
		if area == "archive" {
			for _, key := range keys {
				if key == refs[0].ID {
					continue
				}
				s, err := a.data.ReadSnapshot(area, key)
				if err != nil || strings.Contains(string(s.Body), "请检查配置") {
					t.Fatal("未变正文在后续快照重复保存")
				}
			}
		}
	}
}

func TestMissingOriginStopsReuseAndKeepsOtherEvidence(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	a := openArchive(t, dir)
	in := chatInput()
	first, _ := saveVersion(t, a, in, "1")
	v2 := extend(in, "第二份")
	second, _ := saveVersion(t, a, v2, "2")
	thirdIn := extend(in, "第二份")
	thirdIn.Title = "稍后改过的题目"
	third, _ := saveVersion(t, a, thirdIn, "3")
	permit(t, a, policy.Read, first, "4")
	permit(t, a, policy.Read, third, "5")
	// 只移走增量快照，保留文件记录和人工改名后的阅读版。
	path := filepath.Join(dir, "sources", second.write("", true).Path)
	if err := os.Rename(path, filepath.Join(dir, "sources", "人工移位.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "private", "archive", second.slot(true)), filepath.Join(dir, "移走增量")); err != nil {
		t.Fatal(err)
	}
	if detail, err := a.Read(ctx, third); !errors.Is(err, ErrUnverified) || detail.Input.Title != "" {
		t.Fatal("丢失正文后拼接了其他记录", err)
	}
	if _, err := a.Read(ctx, first); err != nil {
		t.Fatal("单项异常阻断首版")
	}
	again := request(t, a, v2, "6")
	if ok, err := a.Confirmed(ctx, again); ok || !errors.Is(err, ErrUnverified) {
		t.Fatal("原意图遗失被当成未开始", err)
	}
	if _, err := a.Save(ctx, again); !errors.Is(err, ErrUnverified) {
		t.Fatal("重复发起发布", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("自动补写了已经移走的增量")
	}
}

func TestRecoverDeltaReceiptAfterRevoke(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	a := openArchive(t, dir)
	in := fork()
	first, _ := saveVersion(t, a, in, "1")
	next := fork()
	next.Branch.Tip = "a"
	r := request(t, a, next, "2")
	e := beforeMapping(t, a, r)
	rescind(t, a, r.Grant, "3")
	if ok, err := a.Confirmed(ctx, r); err != nil || !ok {
		t.Fatal("撤销抹去增量回执", err)
	}
	if _, err := a.Save(ctx, r); !errors.Is(err, policy.ErrDenied) {
		t.Fatal("补记变相恢复存储许可")
	}
	permit(t, a, policy.Read, e.Ref, "4")
	d, err := a.Read(ctx, e.Ref)
	if err != nil || !reflect.DeepEqual(d.Input, next) {
		t.Fatal("不能恢复只切换分支的版本", err)
	}
	if _, err := a.Read(ctx, first); !errors.Is(err, policy.ErrDenied) {
		t.Fatal("增量读权越界到首版")
	}
	got, err := a.Save(ctx, request(t, a, next, "5"))
	if err != nil || !got.Reused || got.Ref != e.Ref {
		t.Fatal("重导把首次提交改成了新决定")
	}
}

func TestIncrementCollisionNeverReplacesExistingFile(t *testing.T) {
	dir := t.TempDir()
	a := openArchive(t, dir)
	base := chatInput()
	saveVersion(t, a, base, "1")
	next := extend(base, "真正的追加")
	ref := mustRef(t, next)
	path := filepath.Join(dir, "sources", ref.write("", true).Path)
	if err := os.WriteFile(path, []byte("这是人工文件"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"2", "3"} {
		if _, err := a.Save(t.Context(), request(t, a, next, key)); !errors.Is(err, ErrConflict) {
			t.Fatal("把同名人工文件当成新版本", err)
		}
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "这是人工文件" {
		t.Fatal("破坏同名文件")
	}
}

func TestDeltaPublicationMustMatchReservation(t *testing.T) {
	dir := t.TempDir()
	a := openArchive(t, dir)
	ctx := t.Context()
	base := chatInput()
	saveVersion(t, a, base, "1")
	in := extend(base, "合成增量")
	ref := mustRef(t, in)
	r := request(t, a, in, "2")
	e, err := a.reserve(ctx, r, ref)
	if err != nil {
		t.Fatal(err)
	}
	want := ref.store(r.Grant, in.Location)
	// 暂存中的内容即使与传给发布函数的字节相同，仍须与持久登记的阅读版相符。
	stale := append(e.body(), []byte("误用旧版渲染")...)
	if err := a.stage(ctx, e, want, stale); err != nil {
		t.Fatal(err)
	}
	if _, err := a.publish(ctx, e, want, stale); !errors.Is(err, ErrUnverified) {
		t.Fatal("发布了与登记不符的字节", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "sources", e.Write.Path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("未在发布前中止")
	}
}

func TestDeltaBelongsInOriginalFolder(t *testing.T) {
	for _, step := range []string{"missing", "replacement", "changed-parent", "after-stage"} {
		t.Run(step, func(t *testing.T) {
			dir := t.TempDir()
			ctx := t.Context()
			a := openArchive(t, dir)
			first, _ := saveVersion(t, a, chatInput(), "1")
			base := filepath.Join(dir, "sources", first.Source)
			folder := filepath.Join(base, first.ID)
			moved := filepath.Join(dir, "移走")
			next := extend(chatInput(), "再加一条")
			requested := request(t, a, next, "2")
			ref := mustRef(t, next)
			if step == "after-stage" {
				e, err := a.reserve(ctx, requested, ref)
				if err != nil {
					t.Fatal(err)
				}
				if err := a.stage(ctx, e, ref.store(requested.Grant, next.Location), e.body()); err != nil {
					t.Fatal(err)
				}
			}
			if step == "changed-parent" {
				// 内层目录本身没变，只有外层目录被另一目录替换。
				if err := os.Rename(base, moved); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(base, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(filepath.Join(moved, first.ID), folder); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Rename(folder, moved); err != nil {
					t.Fatal(err)
				}
				if step != "missing" {
					if err := os.Mkdir(folder, 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(folder, "对话.md"), []byte("无关路径的人工资料"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			if _, err := a.Save(ctx, requested); !errors.Is(err, ErrConflict) {
				t.Error("会话或上层目录已移动，仍发布增量", err)
			}
			if _, err := os.Stat(filepath.Join(dir, "sources", ref.write("", true).Path)); !errors.Is(err, os.ErrNotExist) {
				t.Error("错位目录里出现增量")
			}
			if step == "missing" {
				if _, err := os.Stat(folder); !errors.Is(err, os.ErrNotExist) {
					t.Error("重建了已移动目录")
				}
			} else if step != "changed-parent" {
				if body, err := os.ReadFile(filepath.Join(folder, "对话.md")); err != nil || string(body) != "无关路径的人工资料" {
					t.Error("触碰了新目录中的人工文件")
				}
			}
		})
	}
}

func TestDeltaUsesPositionInActualSource(t *testing.T) {
	dir := t.TempDir()
	a := openArchive(t, dir)
	first := fork()
	first.Messages[2].Key, first.Messages[3].Key = "choice\tA", "choice A"
	first.Branch.Tip = first.Messages[3].Key
	r, _ := saveVersion(t, a, first, "1")
	later := first
	later.Messages = slices.Delete(slices.Clone(first.Messages), 2, 3)
	later.Messages[2].Position = 3
	later.Branch = nil
	for i, key := range []string{"2", "3"} {
		later.Title += "再核"
		next, _ := saveVersion(t, a, later, key)
		body, err := os.ReadFile(filepath.Join(dir, "sources", next.write("", true).Path))
		if err != nil || !strings.Contains(string(body), "沿用原话 · 见本会话版本 "+r.Version+" 第 4 条") {
			t.Fatalf("第 %d 份增量无法分辨键中不同的空白或沿用了中间版本的序号", i+1)
		}
	}
}

func TestWrongMessagePositionStopsRestore(t *testing.T) {
	a := openArchive(t, t.TempDir())
	initial := chatInput()
	first, _ := saveVersion(t, a, initial, "1")
	more := extend(initial, "后续")
	ref := mustRef(t, more)
	req := request(t, a, more, "2")
	e, err := a.reserve(t.Context(), req, ref)
	if err != nil || e.Delta == nil || e.Delta.Order[1].From != first.Version {
		t.Fatal(err)
	}
	for _, wrong := range []int{0, -1, 1, 3, 4097} {
		e.Delta.Order[1].Position = wrong
		if _, err := a.restore(t.Context(), e.compact()); !errors.Is(err, ErrUnverified) {
			t.Error("按错误的序号借用了其他原话")
		}
	}
}
