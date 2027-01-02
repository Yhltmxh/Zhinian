package library

import (
	"slices"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func TestModelProofBindsOriginalAndPermission(t *testing.T) {
	dir := t.TempDir()
	putNote(t, dir, "样本.md", "---\ntitle: 合成标题\ntags: [标签乙, 未选]\n---\n正文")
	l, root := openNotes(t, t.TempDir(), dir)
	ctx := t.Context()
	read := allowNotes(t, l, root, "1")
	list, err := l.Scan(ctx, read, "", nil)
	if err != nil || len(list.Notes) != 1 {
		t.Fatal(err)
	}
	s, err := l.PinWordSource(ctx, read, list.Notes[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i, f := range s.Fields(policy.Status{})[:2] {
		h, err := l.policy.Head()
		if err != nil {
			t.Fatal(err)
		}
		c := policy.LocalCommand{Action: policy.Read, RequestKey: strings.Repeat(string(rune('a'+i)), 32), ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision}
		if _, err := s.AllowField(ctx, c, f.ID); err != nil {
			t.Fatal(err)
		}
	}
	current, err := l.policy.Status()
	if err != nil {
		t.Fatal(err)
	}
	chosen := s.Fields(current)[:2]
	proof, err := s.ModelProof(chosen)
	if err != nil {
		t.Fatal("原件依据不可用", err)
	}
	for _, bad := range [][]WordField{nil, {chosen[1], chosen[0]}, {chosen[1], chosen[1]}, s.Fields(current)} {
		if _, err := s.ModelProof(bad); err == nil {
			t.Fatal("从无许可或错序字段构造了依据")
		}
	}
	altered := slices.Clone(chosen)
	altered[0].Text = "冒充原文"
	if _, err := s.ModelProof(altered); err == nil {
		t.Fatal("调用者自报的原文成为核对依据")
	}
	fields := []policy.Fragment{{Ref: "s1", Field: "title", Text: "合成标题"}, {Ref: "s2", Field: "tag", Text: "标签乙"}}
	fixed := policy.FixedWordTemplate("用途", "步骤", "版本", "指令")
	target := strings.Repeat("1", 64)
	plan, err := proof.Bind(fields, fixed, target)
	if err != nil || !plan.Valid(current) || len(plan.Digest()) != 64 {
		t.Fatal("合法输入未通过", err)
	}
	for _, edit := range []func(*policy.Fragment){
		func(f *policy.Fragment) { f.Ref = "s3" }, func(f *policy.Fragment) { f.Field = "tag" }, func(f *policy.Fragment) { f.Text = "未选" },
	} {
		forged := slices.Clone(fields)
		edit(&forged[0])
		if _, err := proof.Bind(forged, fixed, target); err == nil {
			t.Fatal("接受了篡改的引用、字段或正文")
		}
	}
	for _, edit := range []func(*policy.WordTemplate){
		func(v *policy.WordTemplate) { v.Purpose += "新" }, func(v *policy.WordTemplate) { v.Version = "2" }, func(v *policy.WordTemplate) { v.Step += "改" }, func(v *policy.WordTemplate) { v.Instruction += "新" },
	} {
		changed := fixed
		edit(&changed)
		if _, err := proof.Bind(fields, changed, target); err == nil {
			t.Fatal("接受了篡改模板")
		}
	}
	for _, other := range []struct {
		template policy.WordTemplate
		target   string
	}{
		{fixed, strings.Repeat("e", 64)}, {policy.FixedWordTemplate("用途", "步骤", "2", "指令"), target},
	} {
		next, err := proof.Bind(fields, other.template, other.target)
		if err != nil || next.Digest() == plan.Digest() {
			t.Fatal("范围未绑定新选项或模板")
		}
	}
	if _, err := proof.Bind(fields[:1], fixed, target); err == nil {
		t.Fatal("允许缩减范围")
	}
	if plan.Valid(policy.Status{}) {
		t.Fatal("无权仍可使用")
	}
	s.Close()
	if plan.Valid(current) {
		t.Fatal("释放后仍可使用旧依据")
	}
}
