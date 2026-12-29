package archive

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func currentHead(t *testing.T, a *Archive) policy.Head {
	t.Helper()
	h, err := a.policy.Head()
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestCategoryIsSeparateAcrossVersionsAndProjects(t *testing.T) {
	dir := t.TempDir()
	a := openArchive(t, dir)
	ctx := t.Context()
	in := chatInput()
	in.ProjectKey, in.ProjectName = "key1", "同名"
	first, _ := saveVersion(t, a, in, "1")
	c := Category{Project: "手动项目", Domain: "工程"}
	key := strings.Repeat("a", 32)
	if _, err := a.Classify(ctx, first, currentHead(t, a), key, c); !errors.Is(err, policy.ErrDenied) {
		t.Fatal("无读权仍能归类", err)
	}
	read := permit(t, a, policy.Read, first, "2")
	h := currentHead(t, a)
	before, err := a.Grouped(ctx, first, h)
	if err != nil || before.Group.Project == "" || before.Group.Domain != "" || before.Category != (Category{}) {
		t.Fatal("丢失来源项目", err)
	}
	orig, err := a.Read(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sources", orig.Path)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{" ", "\t", "\x00", "换\n行", "\u200b", "\ufeff", "保密\u200b", "保\u202e密", "名\u2028称", "\u0301", "\u3164", "\u2800", "保密\u2800", "名\ufe0f", strings.Repeat("a", 129), " 边界"} {
		if _, err := a.Classify(ctx, first, h, key, Category{Domain: bad}); !errors.Is(err, ErrInvalid) {
			t.Fatal("错误分类", err)
		}
	}
	r, err := a.Classify(ctx, first, h, key, c)
	if err != nil || r.Revision != h.Revision+1 {
		t.Fatal("未更新归属", err)
	}
	if _, err := a.Grouped(ctx, first, h); err == nil {
		t.Fatal("旧修订取得新结果")
	}
	if again, err := a.Classify(ctx, first, h, key, c); err != nil || again != r {
		t.Fatal("同键重复修改", err)
	}
	if _, err := a.Classify(ctx, first, h, key, Category{}); !errors.Is(err, policy.ErrConflict) {
		t.Fatal("同键异参", err)
	}
	next := extend(in, "一条新的消息")
	next.ProjectName = "已改名"
	second, _ := saveVersion(t, a, next, "3")
	permit(t, a, policy.Read, second, "4")
	a = New(a.data, policy.New(a.data))
	x, err := a.Grouped(ctx, second, currentHead(t, a))
	if err != nil || x.Input.ProjectName != next.ProjectName || x.Category != c || x.Group.Project != before.Group.Project || x.Group.Manual == "" || x.Group.Domain == "" {
		t.Fatal("丢失独立分类或重导覆盖来源", err)
	}
	if result, err := a.Save(ctx, request(t, a, in, "5")); err != nil || !result.Reused {
		t.Fatal("回导不再复用", err)
	}
	same, err := a.Grouped(ctx, first, currentHead(t, a))
	if err != nil || same.Category != c || same.Input.ProjectName != "同名" || same.Ref != first {
		t.Fatal("回导覆盖手动归类", err)
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(raw, after) {
		t.Fatal("改写原始阅读版")
	}
	other := in
	other.Key = "another"
	other.ProjectKey = "key2"
	two, _ := saveVersion(t, a, other, "6")
	permit(t, a, policy.Read, two, "7")
	y, err := a.Grouped(ctx, two, currentHead(t, a))
	if err != nil || y.Group.Project == x.Group.Project || y.Category != (Category{}) {
		t.Fatal("同名错配", err)
	}
	other.Collection = "set-99"
	other.ProjectKey = in.ProjectKey
	three, _ := saveVersion(t, a, other, "8")
	permit(t, a, policy.Read, three, "9")
	y, err = a.Grouped(ctx, three, currentHead(t, a))
	if err != nil || y.Group.Project == x.Group.Project {
		t.Fatal("跨集合错配", err)
	}
	if _, err := a.Classify(ctx, second, currentHead(t, a), strings.Repeat("b", 32), Category{}); err != nil {
		t.Fatal(err)
	}
	cleared, err := a.Grouped(ctx, first, currentHead(t, a))
	if err != nil || cleared.Group != before.Group || cleared.Category != (Category{}) {
		t.Fatal("未恢复到来源项目", err)
	}
	rescind(t, a, read, "c")
	if got, err := a.Grouped(ctx, first, currentHead(t, a)); !errors.Is(err, policy.ErrDenied) || got.Input.Title != "" {
		t.Fatal("撤权后继续读取", err)
	}
}

func TestMissingCategoryCannotBypassRestrictions(t *testing.T) {
	root := t.TempDir()
	a := openArchive(t, root)
	ref, _ := saveVersion(t, a, chatInput(), "1")
	permit(t, a, policy.Read, ref, "2")
	c := Category{Domain: "合成领域"}
	if _, err := a.Classify(t.Context(), ref, currentHead(t, a), strings.Repeat("3", 32), c); err != nil {
		t.Fatal(err)
	}
	s, err := a.policy.Status()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "private", "archive", "M"+s.CategoryDigest(ref.ID))
	if err := os.Rename(dir, dir+".missing"); err != nil {
		t.Fatal(err)
	}
	if x, err := a.Grouped(t.Context(), ref, s.Head); !errors.Is(err, ErrUnverified) || x.Input.Title != "" {
		t.Fatal("忽略损坏的手动归属", err)
	}
	if _, err := a.Read(t.Context(), ref); err != nil {
		t.Fatal("分类损坏影响原文", err)
	}
}

func TestProjectHistoryCountsUnlistedVersionsWithoutReadingTheirText(t *testing.T) {
	a := openArchive(t, t.TempDir())
	ctx := t.Context()
	in := chatInput()
	in.ProjectKey, in.ProjectName = "design", "原始项目"
	first, _ := saveVersion(t, a, in, "1")
	permit(t, a, policy.Read, first, "2")
	g, err := a.Grouped(ctx, first, currentHead(t, a))
	if err != nil {
		t.Fatal(err)
	}
	r, ok := g.Group.RuleFor("project")
	if !ok {
		t.Fatal("缺来源项目")
	}
	r.Key = strings.Repeat("9", 64)
	s, err := a.policy.Status()
	if err != nil {
		t.Fatal(err)
	}
	s.Restrictions = []policy.Restriction{{ID: "example", Rule: r}}
	if before, err := a.ProjectHistory(ctx, s, []Ref{first}); err != nil || before.Exclusion(g.Group) != "" {
		t.Fatal("无关项目影响首版", err)
	}
	later, _ := saveVersion(t, a, extend(in, "未授权原话"), "3")
	s, err = a.policy.Status()
	if err != nil {
		t.Fatal(err)
	}
	s.Restrictions = []policy.Restriction{{ID: "example", Rule: r}}
	for _, refs := range [][]Ref{{first}, {first, later}} {
		guarded, err := a.ProjectHistory(ctx, s, refs)
		if err != nil || guarded.Exclusion(g.Group) != "unknown" || s.Exclusion(g.Group) != "" {
			t.Fatal("忽略未交付或未授权的后续版本", err)
		}
	}
}
