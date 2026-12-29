package archive

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 选取整版中的一条不改变版本授权，不借阅读版或另一集合的同文取得读权。
func TestCiteOnlyTheExactAuthorizedMessage(t *testing.T) {
	dir := t.TempDir()
	a := openArchive(t, dir)
	ctx := t.Context()
	in := exampleInput()
	ref := mustRef(t, in)
	first := request(t, a, in, "1")
	result, err := a.Save(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	c := Citation{Conversation: ref.ID, Version: ref.Version, Position: 1, Mark: messageVersion(ref.ID, in.Messages[0])}
	deny := func(r Ref, cite Citation) {
		t.Helper()
		if q, err := a.Cite(ctx, r, cite); err == nil || q != (Quote{}) {
			t.Fatal("不应交付原始消息")
		}
	}
	deny(ref, c)
	grant := permit(t, a, policy.Read, ref, "2")
	changed := ref
	changed.Collection = "elsewhere"
	deny(changed, c)
	for _, mislead := range []func(*Citation){
		func(v *Citation) { v.Position = 0 },
		func(v *Citation) { v.Position = 2 },
		func(v *Citation) { v.Position = 3 },
		func(v *Citation) { v.Conversation = "" },
		func(v *Citation) { v.Version = "" }, func(v *Citation) { v.Mark = "" },
	} {
		bad := c
		mislead(&bad)
		deny(ref, bad)
	}
	if err := os.WriteFile(filepath.Join(dir, "sources", result.Ref.path()), []byte("外部批注"), 0600); err != nil {
		t.Fatal(err)
	}
	m := in.Messages[0]
	q, err := a.Cite(ctx, ref, c)
	if err != nil || q != (Quote{Title: in.Title, Role: m.Role, Text: m.Text, At: m.At}) {
		t.Fatal("无法按原样定位归档消息", err)
	}
	rescind(t, a, grant, "3")
	if q, err := a.Cite(ctx, ref, c); !errors.Is(err, policy.ErrDenied) || q != (Quote{}) {
		t.Fatal("撤销阅读后仍提供出处", err)
	}
}

func TestCiteNeedsTheOriginalMount(t *testing.T) {
	dir := t.TempDir()
	in := exampleInput()
	ref := mustRef(t, in)
	c := Citation{Conversation: ref.ID, Version: ref.Version, Position: 2, Mark: messageVersion(ref.ID, in.Messages[1])}
	t.Run("保存", func(t *testing.T) {
		a := openArchive(t, dir)
		if _, err := a.Save(t.Context(), request(t, a, in, "1")); err != nil {
			t.Fatal(err)
		}
		permit(t, a, policy.Read, ref, "2")
	})
	source := filepath.Join(dir, "sources")
	if err := os.Rename(source, filepath.Join(dir, "moved")); err != nil {
		t.Fatal(err)
	}
	a := openArchive(t, dir)
	check := func() {
		t.Helper()
		if q, err := a.Cite(t.Context(), ref, c); err == nil || q != (Quote{}) {
			t.Fatal("资料库不符时仍从笔记跳转")
		}
		if _, err := a.Read(t.Context(), ref); err != nil {
			t.Fatal("独立获准的私有原话应能单独查看", err)
		}
	}
	check()
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	check()
}
