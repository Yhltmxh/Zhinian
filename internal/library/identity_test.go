package library

import (
	"slices"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

func priorNote() binding {
	b := local.Baseline{Identity: "f1", Digest: "d1"}
	return binding{Key: b.Identity, Path: "初始/连接.md", Stable: "N4", Written: b, Seen: b}
}

func seen(name, file, digest, id string) observation {
	return observation{path: name, base: local.Baseline{Identity: file, Digest: digest}, meta: Metadata{ID: id}}
}

func TestGeneratedAndManualStayDistinct(t *testing.T) {
	original := priorNote()
	old := seen(original.Path, "f1", "d1", "N4")
	if got := reconcile([]binding{original}, []observation{old}, local.MarkdownSet{}); len(got) != 1 || got[0] != original {
		t.Fatal("完整助手基线被无故变更")
	}
	unknown := reconcile(nil, []observation{old, seen("手写.md", "f2", "d2", "")}, local.MarkdownSet{})
	if len(unknown) != 2 || unknown[0].Protection != "unknown" || unknown[1].Protection != "manual" || unknown[0].Written != (local.Baseline{}) {
		t.Fatal("用当前字节或编号自证助手归属", unknown)
	}
	if again := reconcile(unknown, []observation{old, seen("手写.md", "f2", "d2", "")}, local.MarkdownSet{}); !slices.Equal(unknown, again) {
		t.Fatal("原样重扫改写身份记录")
	}
}

func TestDurableProtection(t *testing.T) {
	original := priorNote()
	old := seen(original.Path, "f1", "d1", "N4")
	for _, next := range [][]observation{
		{seen(original.Path, "f1", "d2", "N4")},
		{seen(original.Path, "f1", "d3", "")},
		{seen(original.Path, "f1", "d4", "N9")},
		{seen(original.Path, "f2", "d1", "N4")},
		{old, seen("复制.md", "f2", "d1", "N4")},
		nil,
	} {
		got := reconcile([]binding{original}, next, local.MarkdownSet{})
		if len(got) == 0 || got[0].Written != original.Written || got[0].Key != original.Key || got[0].Protection == "" {
			t.Fatalf("未对身份缺口或外改持续保护 %+v", got)
		}
		if len(next) == 2 && (len(got) != 2 || got[0].Issue != "duplicate" || got[1].Issue != "duplicate" || got[1].Protection == "") {
			t.Fatal("复制 ID 未整组阻断", got)
		}
		restored := reconcile(got, []observation{old}, local.MarkdownSet{})
		for _, item := range restored {
			if item.Protection == "" {
				t.Fatal("还原字节后自动解除了保护", item)
			}
		}
	}
}

func TestMoveOnlyWithEvidence(t *testing.T) {
	for _, stable := range []string{"N4", ""} {
		origin := priorNote()
		origin.Stable = stable
		if stable == "" {
			origin.Written = local.Baseline{}
			origin.Protection = "manual"
		}
		moved := seen("新的/管理.md", "f1", "d1", stable)
		got := reconcile([]binding{origin}, []observation{moved}, local.MarkdownSet{})
		if len(got) != 1 || got[0].Key != origin.Key || got[0].Previous != origin.Path || got[0].Path != moved.path || got[0].Protection != origin.Protection || got[0].Issue != "" {
			t.Fatal("稳定文件身份未能重定位", got)
		}
		moved.base.Identity = "f2"
		copied := reconcile([]binding{origin}, []observation{moved}, local.MarkdownSet{})
		if stable == "" {
			if len(copied) != 2 || !copied[0].Missing || copied[1].Issue != "possible" {
				t.Fatal("仅凭唯一摘要自动认领迁移", copied)
			}
		} else if len(copied) != 1 || copied[0].Path != moved.path || copied[0].Protection == "" || copied[0].Key != origin.Key {
			t.Fatal("唯一稳定 ID 和相同字节未能保守定位", copied)
		}
		moved.base.Digest = "d9"
		movedAgain := reconcile([]binding{origin}, []observation{moved}, local.MarkdownSet{})
		if len(movedAgain) != 2 || !movedAgain[0].Missing || movedAgain[1].Protection == "" || stable != "" && movedAgain[1].Issue != "uncertain" {
			t.Fatal("把另一个身份且改写过的文件直接认作原件", movedAgain)
		}
	}
}

func TestSwappedAndDuplicatedIDsDoNotDependOnOrder(t *testing.T) {
	original := priorNote()
	for _, reverse := range []bool{false, true} {
		files := []observation{seen(original.Path, "f2", "d1", "N4"), seen("移走.md", "f1", "d1", "N4")}
		if reverse {
			slices.Reverse(files)
		}
		got := reconcile([]binding{original}, files, local.MarkdownSet{})
		if len(got) != 2 || got[0].Seen.Identity != "f1" || got[1].Seen.Identity != "f2" || got[0].Issue != "duplicate" || got[1].Issue != "duplicate" {
			t.Fatal("同名副本夺取原件的历史", got)
		}
	}
}
