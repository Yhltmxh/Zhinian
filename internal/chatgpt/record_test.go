package chatgpt

import (
	_ "embed"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/archive"
)

// 人工编排的字段组合，不是对真实账号格式的兼容承诺。
//
//go:embed testdata/linear.json
var linear string

// 单条解析断言只比较来源字段。身份和计量另由整批测试核对。
func decode(raw []byte, collection, location string) (archive.Input, issue) {
	r, why := readRecord(raw, collection, location)
	return r.Input, why
}

func alter(t *testing.T, old, replacement string) string {
	t.Helper()
	if !strings.Contains(linear, old) {
		t.Fatal("合成夹具缺字段")
	}
	return strings.Replace(linear, old, replacement, 1)
}

func TestTextConversation(t *testing.T) {
	in, why := decode([]byte(linear), "set-2", "条目 2 · 会话 3")
	want := archive.Input{Source: "chatgpt", Collection: "set-2", Key: "conversation-1", Location: "条目 2 · 会话 3", Title: "合成对话 · 复查计划", Created: "2024-01-01T00:00:00.123456Z", ProjectKey: "p-1", ProjectName: "演练", Messages: []archive.Message{
		{Position: 1, Key: "m1", Role: "user", Text: "  保留这些空格。\n\n"},
		{Position: 2, Key: "m2", Parent: "m1", Role: "assistant", At: "2024-01-01T09:00:00+08:00", Text: "    return 1\n"},
	}}
	if why != complete || !reflect.DeepEqual(in, want) {
		t.Fatalf("未按父子关系还原角色、时间、原话和项目，分类 %d", why)
	}
	for _, change := range [][2]string{
		{`"role": "user"`, `"role": "tool"`},
		{`"project_name": "演练"`, `"gizmo_id": "猜测"`},
		{`"conversation_id": "conversation-1",`, ""},
		{`"create_time": null`, `"create_time": -0.000000001`},
	} {
		changed, why := decode([]byte(alter(t, change[0], change[1])), "set-2", want.Location)
		if why != complete {
			t.Fatal("可辨认的备用字段失效")
		}
		switch change[1] {
		case `"role": "tool"`:
			if changed.Messages[0].Role != "unknown" {
				t.Fatal("猜测角色")
			}
		case `"gizmo_id": "猜测"`:
			if changed.ProjectKey != "" || changed.ProjectName != "" {
				t.Fatal("凭名称或工具猜测项目")
			}
		case "":
			if !reflect.DeepEqual(in, changed) {
				t.Fatal("同一会话的可用键被忽略")
			}
		default:
			if changed.Messages[0].At != "1969-12-31T23:59:59.999999999Z" {
				t.Fatal("丢失时刻精度")
			}
		}
	}
}

func TestUnclearConversation(t *testing.T) {
	for _, tc := range []struct {
		old, new string
		reason   issue
	}{
		{`"conversation_id": "conversation-1"`, `"conversation_id":"different"`, invalid},
		{`"id": "m2"`, `"id": "m1"`, invalid},
		{`"id": "m2"`, `"id": null`, unmatched},
		{`"attachments": []`, `"attachments":[{"id":"image"}]`, unsupported},
		{`"content_type": "code"`, `"content_type":"image"`, unsupported},
		{`"parts": [`, `"parts": [{"type":"asset"},`, unsupported},
		{`"text": "    return 1\n"`, `"text": ""`, invalid},
		{"1704067200.123456", "1704067200.1234567891", invalid},
		{"1704067200.123456", "1e1000", invalid},
		{"1704067200.123456", `"2025-02-29T10:00:00Z"`, invalid},
		{`"extra":`, `"title": null,"extra":`, invalid},
		{`"title":`, `"missing":`, invalid},
	} {
		in, why := decode([]byte(alter(t, tc.old, tc.new)), "set-1", "位置")
		if why != tc.reason || !reflect.DeepEqual(in, archive.Input{}) {
			t.Errorf("未隔离 %s，分类 %d", tc.old, why)
		}
	}
	for _, other := range []string{`{"id":1,"title":"无关"}`, `[]`, `{"profile":true}`, `"text"`} {
		if _, why := decode([]byte(other), "set-1", "位置"); why != unknown {
			t.Error("混入其他结构")
		}
	}
}

func TestRepeatAmbiguity(t *testing.T) {
	raw := alter(t, `"parent": "a"`, `"parent": null`)
	raw = strings.Replace(raw, `"id": "a"`, `"id": "different"`, 1)
	for range 128 {
		if _, why := decode([]byte(raw), "set-1", "位置"); why != invalid {
			t.Fatal("多根掩盖了损坏节点")
		}
	}
}

func TestOtherAttachmentLocations(t *testing.T) {
	for _, target := range []string{`"content_type": "text"`, `"id": "m1"`, `"conversation_id": "conversation-1"`} {
		raw := alter(t, target, target+`,"attachments":[{"id":"synthetic-image"}]`)
		if _, why := decode([]byte(raw), "set-3", "位置"); why != unsupported {
			t.Error("遗漏显式附件字段", target)
		}
	}
}

func TestMalformedOther(t *testing.T) {
	for _, raw := range []string{"\"\xff\"", `[{"field":1,"field":2}]`} {
		if _, why := decode([]byte(raw), "set-1", "位置"); why != invalid {
			t.Fatal("未知类型掩盖了损坏的编码或重复键")
		}
	}
}

func TestBlankExportFields(t *testing.T) {
	blank := "  \ufeff \u2000\ufeff "
	// 浏览器还会把 BOM 当成空白。只检查必填项，不能通过修剪改动其他原话。
	for _, missing := range []string{"合成对话 · 复查计划", "    return 1\\n", "  保留这些空格。\\n\\n", "m1", "conversation-1"} {
		in, why := decode([]byte(strings.ReplaceAll(linear, missing, blank)), "set-1", "测试")
		if why == complete || !reflect.DeepEqual(in, archive.Input{}) {
			t.Errorf("空白字段未隔离 %s", missing)
		}
	}
	for _, missing := range []string{"p-1", "演练"} {
		in, why := decode([]byte(alter(t, missing, "\ufeff")), "set-1", "测试")
		if why != complete || in.ProjectName != "" || in.ProjectKey != "" {
			t.Error("缺项目仍展示为可用")
		}
	}
	in, why := decode([]byte(alter(t, "保留这些空格。", "\ufeff保留这些空格。\ufeff")), "set-1", "测试")
	if why != complete || in.Messages[0].Text != "  \ufeff保留这些空格。\ufeff\n\n" {
		t.Error("有效原话被改写")
	}
}

func TestSnapshotOnlyWhenKeyAbsent(t *testing.T) {
	snapshot := strings.NewReplacer(`"id": "conversation-1",`, "", `"conversation_id": "conversation-1",`, "").Replace(linear)
	row, why := readRecord([]byte(snapshot), "set-1", "位置")
	if why != complete || row.Key != "" || row.Ref.Scope() == "" || len(row.Messages) != 2 {
		t.Fatalf("缺会话键但保留完整消息标识时不能精确归档 %d", why)
	}
	for _, bad := range []string{
		strings.Replace(snapshot, `"title":`, `"id":null,"title":`, 1),
		strings.Replace(snapshot, `"title":`, `"conversation_id":"  ","title":`, 1),
		strings.Replace(snapshot, `"id": "m2",`, "", 1),
	} {
		if _, why := readRecord([]byte(bad), "set-1", "位置"); why != unmatched {
			t.Fatal("明显损坏的键或缺消息身份被当成可用快照")
		}
	}
}

// README 的两份文件在同一集合内应能直接复现严格追加。
func TestDemoExports(t *testing.T) {
	first, why := readRecord([]byte(linear), "set-1", "位置 1")
	if why != complete {
		t.Fatal(why)
	}
	raw, err := os.ReadFile("testdata/append.json")
	if err != nil {
		t.Fatal(err)
	}
	second, why := readRecord(raw, "set-1", "位置 2")
	if why != complete || second.Ref.ID != first.Ref.ID || second.Ref.Version == first.Ref.Version || second.Branch != nil ||
		len(second.Messages) != len(first.Messages)+1 || !slices.Equal(second.Messages[:len(first.Messages)], first.Messages) ||
		second.Messages[len(first.Messages)].Parent != "m2" || second.Messages[len(first.Messages)].Text != "先核对原文，再记录结论。" {
		t.Fatal("仓内示例未能复现同一会话的末尾追加")
	}
}
