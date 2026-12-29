package chatgpt

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
)

func TestInspectMixed(t *testing.T) {
	input := "\ufeff\t [" + strings.Join([]string{
		linear,
		alter(t, "合成对话", "\xff"),
		`{"id":"other"}`,
		alter(t, `"id": "m2"`, `"id": null`),
		alter(t, `"attachments": []`, `"attachments":[{}]`),
		alter(t, `"extra":`, `"title":"bad","extra":`),
		linear}, ",") + "]\n"
	r, err := Inspect(t.Context(), iotest.OneByteReader(strings.NewReader(input)), 8)
	if err != nil || len(r.Inputs) != 2 || r.Inputs[1].Location != "条目 1 · 会话 7" || r.Inputs[0].Collection != "set-8" || r.Invalid != 2 || r.Unrecognized != 1 || r.Unmatched != 1 || r.Unsupported != 1 || r.Ignored != 0 {
		t.Fatal("中间异常阻断好记录或分类错误", err)
	}
	r, err = Inspect(t.Context(), strings.NewReader(linear), 8)
	if err != nil || len(r.Inputs) != 1 {
		t.Fatal("不能识别单条结构")
	}
}

func denied(t *testing.T, r io.Reader, wanted error) {
	t.Helper()
	result, err := Inspect(t.Context(), r, 1)
	if !errors.Is(err, wanted) || !reflect.DeepEqual(result, Report{}) {
		t.Fatalf("失败仍交出内容或错误分类不符，得到 %v，期望 %v", err, wanted)
	}
}

func TestInspectionFailsClosed(t *testing.T) {
	for _, s := range []string{"", "[]", "null", "<html>", "[" + linear + ",", linear + "\n{}", linear + " private-title"} {
		denied(t, strings.NewReader(s), ErrFormat)
	}
	denied(t, io.MultiReader(strings.NewReader(linear), iotest.ErrReader(errors.New("不应回显"))), ErrFormat)
	denied(t, strings.NewReader("["+strings.Repeat("{},", 1000)+linear+"]"), ErrLimit)
	denied(t, strings.NewReader(strings.Repeat("[", 60)+strings.Repeat("]", 60)), ErrLimit)
	denied(t, strings.NewReader(`[{"value":"`+strings.Repeat("a", 4<<20)+`"}]`), ErrLimit)
	denied(t, strings.NewReader(strings.Repeat(" ", MaxUpload)+linear), ErrLimit)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r, err := Inspect(ctx, strings.NewReader(linear), 1); !errors.Is(err, context.Canceled) || len(r.Inputs) != 0 {
		t.Fatal("取消后仍解析")
	}
	if _, err := Inspect(t.Context(), strings.NewReader(linear), 0); !errors.Is(err, ErrFormat) {
		t.Fatal("未选集合获准")
	}
}

func FuzzInspect(f *testing.F) {
	for _, seed := range []string{linear, branching, "[" + linear + "]", "[]", "\xff", "PK\x03\x04", `[{"x":"y"}]`} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 1<<16 {
			return
		}
		r, err := Inspect(t.Context(), strings.NewReader(s), 1)
		if err != nil && (!reflect.DeepEqual(r, Report{}) || err != ErrLimit && err != ErrFormat && !errors.Is(err, context.DeadlineExceeded)) {
			t.Fatal("错误包含来源或交出部分记录")
		}
		if err == nil && (len(r.Inputs)+r.Invalid+r.Unrecognized+r.Unsupported+r.Unmatched == 0 || len(r.Inputs) > 1000) {
			t.Fatal("条数越界")
		}
		for _, in := range r.Inputs {
			path := in.Selected()
			if (len(path) == 0) != (in.Branch != nil && in.Branch.Tip == "") {
				t.Fatal("当前路径与导出不符")
			}
			for i, m := range path {
				if i == 0 && m.Parent != "" || i > 0 && m.Parent != path[i-1].Key {
					t.Fatal("跨分支连读")
				}
			}
		}
	})
}

func TestLimitWhileReading(t *testing.T) {
	raw := strings.NewReader("[" + linear + `,{"long":"` + strings.Repeat("a", 9<<20) + `"}]`)
	size := raw.Len()
	denied(t, raw, ErrLimit)
	if size-raw.Len() > len(linear)+(4<<20)+(16<<10) {
		t.Fatal("超限后仍读取整条记录")
	}
}

func TestBoundNormalizedTotal(t *testing.T) {
	// 短缺口可以反复引用同一个长消息键。每项单独可读，合计仍须符合内存上限。
	nodes := make([]string, 488)
	for i := range nodes {
		nodes[i] = fmt.Sprintf("\"missing%d\"", i)
	}
	raw := strings.Replace(linear, `"id": "m2"`, `"id":"`+strings.Repeat("k", 4096)+`"`, 1)
	raw = strings.Replace(raw, `"children": []`, `"children":[`+strings.Join(nodes, ",")+`]`, 1)
	if r, err := Inspect(t.Context(), strings.NewReader(raw), 1); err != nil || len(r.Inputs) != 1 {
		t.Fatal("未核实单项在上限内")
	}
	denied(t, strings.NewReader("["+strings.Repeat(raw+",", 17)+raw+"]"), ErrLimit)
}
