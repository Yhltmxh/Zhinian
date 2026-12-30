package app

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

func example(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/example.json")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestInspectOriginal(t *testing.T) {
	// 需求 8.1 的选项和阶段字母含义不同，逐句保留以供后续核对。
	want := []Message{
		{"assistant", "A 表示只做本地归档，B 表示增加最小 Web 管理界面。月预算可以先用 100 元举例。"},
		{"user", "我选 B。预算还没定。后台用 Go，前端用 React。"},
		{"assistant", "是否在第一版同时接入 Zotero 并向其他 Agent 提供服务？"},
		{"user", "这两项都暂缓。第一步先导入 ChatGPT，试提炼后给我预览。下一阶段加上 Codex、检索、对话和编辑器，作为第一个可用版本。"},
	}
	got, err := InspectDemo([]byte("[" + example(t) + "]"))
	if err != nil || len(got.Ready) != 1 || !reflect.DeepEqual(got.Ready[0].Messages, want) {
		t.Fatalf("需保留四条原话与角色顺序，返回 %d 条会话，错误 %v", len(got.Ready), err)
	}
}

func TestInspectExactCopy(t *testing.T) {
	sample := example(t)
	data := "[" + sample + "," + sample + "," + strings.Replace(sample, "我选 B", "  我选 B", 1) + "]"
	got, err := InspectDemo([]byte(data))
	if err != nil || len(got.Ready) != 2 || got.Duplicates != 1 || got.Invalid != 0 {
		t.Fatalf("同题且缩进不同要保留，得到 %d 有效、%d 重复、%d 异常", len(got.Ready), got.Duplicates, got.Invalid)
	}
}

func TestInspectBadRecords(t *testing.T) {
	sample := example(t)
	bad := []string{`{}`, `null`, `{"title":"不能导入","messages":[]}`, `{"title":"X","messages":[{"role":"user"}]}`,
		strings.Replace(sample, "assistant", "authority", 1), strings.Replace(sample, "title", "Title", 1), strings.Replace(sample, "title\":", "extra\":1,\"title\":", 1)}
	got, err := InspectDemo([]byte("[" + strings.Join(bad, ",") + "," + sample + "]"))
	if err != nil || got.Invalid != len(bad) || len(got.Ready) != 1 || got.Duplicates != 0 {
		t.Fatalf("异常应逐条计数且不影响正常项，得到 %d/%d，错误 %v", got.Invalid, len(bad), err)
	}
	for _, input := range []string{"null", "[]", "{}", "[", "[{},{}] false", "[" + strings.Repeat("{},", 1000) + "{}]", strings.Repeat(" ", 1<<20) + "[{}]"} {
		if _, err := InspectDemo([]byte(input)); err == nil {
			t.Errorf("应拒绝格式错误、过量或空的数组，长度 %d", len(input))
		}
	}
}

func TestDemoDuplicateFieldIsolated(t *testing.T) {
	good := example(t)
	bad := strings.Replace(good, "{", `{"title":"重复字段",`, 1)
	got, err := InspectDemo([]byte("[" + good + "," + bad + "," + good + "]"))
	if err != nil || len(got.Ready) != 1 || got.Duplicates != 1 || got.Invalid != 1 {
		t.Fatalf("可分条时只隔离含重名字段的项，错误 %v", err)
	}
}
