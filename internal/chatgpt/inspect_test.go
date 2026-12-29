package chatgpt

import (
	"context"
	"errors"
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
		alter(t, `"current_node": "b"`, `"current_node": "missing"`),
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
