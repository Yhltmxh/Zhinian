package local

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	imeExampleDict  = "合成词典\n"
	imeExampleTable = "合成短语\n"
)

func imePairTarget(t *testing.T) (*IMETarget, string) {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	d, target := imeMount(t, t.TempDir(), dir)
	t.Cleanup(func() { release(t, d) })
	return target, dir
}

func stageExample(t *testing.T, target *IMETarget, space IMESpace, id string) IMEStamp {
	t.Helper()
	p, err := target.StageIME(t.Context(), space, id, imeExampleDict, imeExampleTable)
	if err != nil {
		t.Fatal("暂存", err)
	}
	if !p.Valid() || p.Operation != id || p.Target != target.Site().ID() || p.Dictionary.Digest != digest([]byte(imeExampleDict)) || p.Table.Digest != digest([]byte(imeExampleTable)) {
		t.Fatal("没有核对目录与两份文件的独立身份和摘要")
	}
	return p
}

func assertPair(t *testing.T, dir string) {
	t.Helper()
	names, err := os.ReadDir(dir)
	if err != nil || len(names) != 2 {
		t.Fatal("目录内未恰好保留两表", err)
	}
	for name, want := range map[string]string{"zhinian.dict.yaml": imeExampleDict, "zhinian_phrase.txt": imeExampleTable} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != want {
			t.Fatal("未按指定字节交付", err)
		}
	}
}

func TestIMEWholePair(t *testing.T) {
	target, dir := imePairTarget(t)
	ctx := t.Context()
	empty := IMESpace{}
	first := "E" + strings.Repeat("1", 64)
	for _, bad := range []string{"", "E1", "../" + first, "E" + strings.Repeat("G", 64)} {
		if _, err := target.StageIME(ctx, empty, bad, "词", "句"); err == nil {
			t.Fatal("允许调用者传入路径")
		}
	}
	for _, data := range [][2]string{{"", "有"}, {"有", ""}, {strings.Repeat("长", 1<<20), "有"}} {
		if _, err := target.StageIME(ctx, empty, first, data[0], data[1]); err == nil {
			t.Fatal("允许无界或缺少文件的版本")
		}
	}
	p := stageExample(t, target, empty, first)
	if target.VerifyIME(ctx, p) == nil {
		t.Fatal("未发布被识别为成品")
	}
	assertPair(t, filepath.Join(dir, p.temporary()))
	if _, err := target.StageIME(ctx, empty, first, "词", "句"); err == nil {
		t.Fatal("第二次暂存可以覆盖第一批")
	}
	if err := target.PublishIME(ctx, empty, p); err != nil {
		t.Fatal("发布", err)
	}
	if target.PublishIME(ctx, empty, p) == nil {
		t.Fatal("重复发布")
	}
	if err := target.VerifyIME(ctx, p); err != nil {
		t.Fatal("无法复查", err)
	}
	assertPair(t, filepath.Join(dir, p.Operation))
	if _, err := os.Lstat(filepath.Join(dir, p.temporary())); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("发布后仍留暂存")
	}
	next := IMESpace{History: []IMESite{target.Site()}, Outputs: []IMEFolder{p.IMEFolder}, Required: []IMEStamp{p}}
	if err := target.Check(next); err != nil {
		t.Fatal(err)
	}
	if _, err := target.StageIME(ctx, next, first, "词", "句"); err == nil {
		t.Fatal("操作号冲突仍写入")
	}
	q := stageExample(t, target, next, "E"+strings.Repeat("2", 64))
	if err := target.PublishIME(ctx, next, q); err != nil {
		t.Fatal("另导", err)
	}
	if p.Directory == q.Directory || p.Table.File == q.Table.File || p.Dictionary.File == q.Dictionary.File {
		t.Fatal("复用了旧版")
	}
	assertPair(t, filepath.Join(dir, first))
	assertPair(t, filepath.Join(dir, q.Operation))
	if err := os.WriteFile(filepath.Join(dir, first, "zhinian_phrase.txt"), []byte("合成外改\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if target.VerifyIME(ctx, p) == nil || target.VerifyIME(ctx, q) != nil {
		t.Fatal("相同长度的外改未单独检出")
	}
}

func TestIMEChangedStage(t *testing.T) {
	for _, reason := range []string{"改词", "另建同文", "改大写", "缺短语", "硬链接", "混入额外文件", "外部抢建", "目标有新增", "目录替换", "跨任务", "取消"} {
		t.Run(reason, func(t *testing.T) {
			target, dir := imePairTarget(t)
			ctx := t.Context()
			p := stageExample(t, target, IMESpace{}, "E"+strings.Repeat("3", 64))
			stage := filepath.Join(dir, p.temporary())
			dict := filepath.Join(stage, "zhinian.dict.yaml")
			phrase := filepath.Join(stage, "zhinian_phrase.txt")
			final := filepath.Join(dir, p.Operation)
			marker := filepath.Join(t.TempDir(), "保留")
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			switch reason {
			case "改词":
				must(os.WriteFile(dict, []byte("合成外改\n"), 0600))
			case "另建同文":
				must(os.Rename(dict, marker))
				must(os.WriteFile(dict, []byte(imeExampleDict), 0600))
			case "改大写":
				must(os.Rename(dict, filepath.Join(stage, "Zhinian.dict.yaml")))
			case "缺短语":
				must(os.Rename(phrase, marker))
			case "硬链接":
				must(os.Link(phrase, marker))
			case "混入额外文件":
				must(os.WriteFile(filepath.Join(stage, "人工"), []byte("不动"), 0600))
			case "外部抢建":
				must(os.Mkdir(final, 0700))
			case "目标有新增":
				must(os.WriteFile(filepath.Join(dir, "人工"), []byte("不动"), 0600))
			case "目录替换":
				must(os.Rename(stage, marker))
				must(os.Mkdir(stage, 0700))
				for _, name := range []string{"zhinian.dict.yaml", "zhinian_phrase.txt"} {
					must(os.Rename(filepath.Join(marker, name), filepath.Join(stage, name)))
				}
			case "跨任务":
				p.Target = strings.Repeat("1", 64)
			case "取消":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			if err := target.PublishIME(ctx, IMESpace{}, p); err == nil {
				t.Fatal("发布了未核准的目录")
			}
			if _, err := os.Lstat(stage); err != nil {
				t.Fatal("原暂存未保留")
			}
			if reason == "外部抢建" {
				if list, err := os.ReadDir(final); err != nil || len(list) != 0 {
					t.Fatal("覆盖了抢建目录")
				}
			} else if _, err := os.Lstat(final); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("拒绝后仍有成品")
			}
		})
	}
}

type imeFault struct {
	syncWriter
	fault string
}

var errIMEFault = errors.New("合成文件故障")

func (f imeFault) Write(b []byte) (int, error) {
	if f.fault == "磁盘满" {
		return 0, errIMEFault
	}
	if f.fault == "短写" {
		return f.syncWriter.Write(b[:len(b)-1])
	}
	return f.syncWriter.Write(b)
}
func (f imeFault) Sync() error {
	if f.fault == "同步" {
		return errIMEFault
	}
	return f.syncWriter.Sync()
}
func (f imeFault) Close() error {
	err := f.syncWriter.Close()
	if f.fault == "关闭" {
		return errors.Join(err, errIMEFault)
	}
	return err
}

func TestIMEWritesFailBeforePublication(t *testing.T) {
	for _, fault := range []string{"短写", "磁盘满", "同步", "关闭", "回读"} {
		t.Run(fault, func(t *testing.T) {
			target, dir := imePairTarget(t)
			id := "E" + strings.Repeat("5", 64)
			n := 0
			p, err := target.stageIME(t.Context(), IMESpace{}, id, imeExampleDict, imeExampleTable, func(f syncWriter, b []byte) error {
				n++
				if n == 1 {
					return writeAndClose(f, b)
				}
				if fault == "回读" {
					return writeAndClose(f, []byte("合成外改\n"))
				}
				return writeAndClose(imeFault{f, fault}, b)
			})
			want := errIMEFault
			if fault == "短写" {
				want = io.ErrShortWrite
			}
			if n != 2 || err == nil || fault != "回读" && !errors.Is(err, want) || p.Valid() {
				t.Fatal("未捕获第二份文件故障", n, err)
			}
			if _, err := os.Lstat(filepath.Join(dir, id)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("故障留下成品")
			}
		})
	}
}

func TestIMEDiscardNeedsCompleteProof(t *testing.T) {
	for _, cause := range []string{"取消", "成品", "缺件", "额外文件", "换档", "抢建"} {
		t.Run(cause, func(t *testing.T) {
			target, root := imePairTarget(t)
			p := stageExample(t, target, IMESpace{}, "E"+strings.Repeat("d", 64))
			ctx := t.Context()
			stage := filepath.Join(root, p.temporary())
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			switch cause {
			case "成品":
				must(target.PublishIME(ctx, IMESpace{}, p))
			case "缺件":
				must(os.Rename(filepath.Join(stage, "zhinian.dict.yaml"), filepath.Join(t.TempDir(), "旧版")))
			case "额外文件":
				must(os.WriteFile(filepath.Join(stage, "外部"), []byte("人工"), 0600))
			case "换档":
				must(os.WriteFile(filepath.Join(stage, "zhinian_phrase.txt"), []byte("合成外改\n"), 0600))
			case "抢建":
				must(os.Mkdir(filepath.Join(root, p.Operation), 0700))
			}
			err := target.DiscardIME(ctx, IMESpace{}, p)
			if cause == "取消" {
				if err != nil || target.Check(IMESpace{}) != nil || target.DiscardIME(ctx, IMESpace{}, p) == nil {
					t.Fatal("未按完整依据仅撤销一次", err)
				}
				return
			}
			if err == nil {
				t.Fatal("无法确认完整暂存仍清理")
			}
			if cause == "成品" {
				assertPair(t, filepath.Join(root, p.Operation))
				return
			}
			if got, err := os.ReadFile(filepath.Join(stage, "zhinian_phrase.txt")); err != nil || len(got) == 0 {
				t.Fatal("拒绝时删除了原件")
			}
		})
	}
}

// 在两份原件已经核对、撤回准备执行的取消点，插入第三份外来文件。
type imeDiscardProbe struct {
	context.Context
	calls  int
	insert func()
}

func (c *imeDiscardProbe) Err() error {
	c.calls++
	if c.calls == 3 {
		c.insert()
	}
	return c.Context.Err()
}
func TestIMELateDiscard(t *testing.T) {
	target, root := imePairTarget(t)
	p := stageExample(t, target, IMESpace{}, "E"+strings.Repeat("9", 64))
	stage := filepath.Join(root, p.temporary())
	entered := false
	probe := &imeDiscardProbe{Context: t.Context(), insert: func() {
		entered = true
		if err := os.WriteFile(filepath.Join(stage, "人工"), []byte("不动"), 0600); err != nil {
			t.Fatal(err)
		}
	}}
	if err := target.DiscardIME(probe, IMESpace{}, p); err == nil || !entered {
		t.Fatal("没有覆盖迟到的文件", err)
	}
	if names, err := os.ReadDir(stage); err != nil || len(names) != 3 {
		t.Fatal("发现陌生文件之前已经删除了原件")
	}
}

func TestIMEPriorReceiptChanged(t *testing.T) {
	target, root := imePairTarget(t)
	ctx := t.Context()
	p := stageExample(t, target, IMESpace{}, "E"+strings.Repeat("3", 64))
	if err := target.PublishIME(ctx, IMESpace{}, p); err != nil {
		t.Fatal(err)
	}
	next := IMESpace{History: []IMESite{target.Site()}, Outputs: []IMEFolder{p.IMEFolder}, Required: []IMEStamp{p}}
	q := stageExample(t, target, next, "E"+strings.Repeat("4", 64))
	file := filepath.Join(root, p.Operation, imeTable)
	if err := os.WriteFile(file, []byte("合成外改\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if target.PublishIME(ctx, next, q) == nil {
		t.Fatal("暂存时有效的上次回执被外改后仍可发布")
	}
	assertPair(t, filepath.Join(root, q.temporary()))
	if b, err := os.ReadFile(file); err != nil || string(b) != "合成外改\n" {
		t.Fatal("外改版本未保留")
	}
}
