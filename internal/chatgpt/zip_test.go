package chatgpt

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"strings"
	"testing"
)

type fixture struct {
	name, body string
	mode       fs.FileMode
}

func pack(t *testing.T, files ...fixture) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, f := range files {
		h := zip.FileHeader{Name: f.name, Method: zip.Deflate}
		if f.mode != 0 {
			h.SetMode(f.mode)
		}
		if f.name == "stored" {
			h.Method = zip.Store
		}
		body, err := w.CreateHeader(&h)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(f.name, "/") {
			continue
		}
		if _, err = body.Write([]byte(f.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMixedArchive(t *testing.T) {
	raw := pack(t, fixture{name: "分卷/", mode: fs.ModeDir | 0700},
		fixture{name: "分卷/a", body: "\ufeff[" + linear + ",{}]"},
		fixture{name: "not-data.json", body: "<html><script>throw 1</script></html>"},
		fixture{name: "renamed.htm", body: alter(t, "复查", "重读")},
		fixture{name: "empty"}, fixture{name: "text", body: "   "})
	report, err := Inspect(t.Context(), bytes.NewReader(raw), 1)
	if err != nil || len(report.Inputs) != 2 || report.Inputs[0].Location != "条目 2 · 会话 1" || report.Inputs[1].Location != "条目 4 · 会话 1" || report.Ignored != 3 || report.Unrecognized != 1 || report.Inputs[1].Title != "合成对话 · 重读计划" {
		t.Fatal("未识别多条目，或按文件名解释了内容", err)
	}
}

func TestUnsafeArchive(t *testing.T) {
	first := fixture{name: "a", body: linear}
	for _, name := range []string{"../outside", "x/../../x", "/abs", "C:/file", "../a/", "a//b", "a/./b", "folder\\x", "con.txt", "com¹", "aux .txt", "x:stream", "a", "A", "a/b", "b.", "b ", "<x>", "lpt1.mp4", "x/\x00", "\xff"} {
		denied(t, bytes.NewReader(pack(t, first, fixture{name: name, body: "ignored"})), ErrFormat)
	}
	for _, second := range []fixture{
		{name: "link", body: "path", mode: fs.ModeSymlink | 0700},
		{name: "nested", body: string(pack(t, first))},
		{name: "bad", body: "[" + linear},
	} {
		denied(t, bytes.NewReader(pack(t, first, second)), ErrFormat)
	}
	// 首条正确也不能在后面的资产失真或包截断时交出半份结果。
	raw := pack(t, first, fixture{name: "stored", body: "corruption-marker"})
	i := bytes.Index(raw, []byte("corruption-marker"))
	if i < 0 {
		t.Fatal("合成包没有未压缩条目")
	}
	raw[i] = 'x'
	denied(t, bytes.NewReader(raw), ErrFormat)
	denied(t, bytes.NewReader(raw[:len(raw)-10]), ErrFormat)
	denied(t, bytes.NewReader(pack(t, fixture{name: "nothing", body: "plain"})), ErrFormat)
}

func TestArchiveInputLimits(t *testing.T) {
	files := make([]fixture, 1025)
	for i := range files {
		files[i] = fixture{name: "x"}
	}
	denied(t, bytes.NewReader(pack(t, files...)), ErrLimit)
	// 即使条目看似无关也计入解压上限。
	growth := strings.Repeat("a", 32<<20)
	denied(t, bytes.NewReader(pack(t, fixture{name: "x", body: growth + "a"})), ErrLimit)
	denied(t, bytes.NewReader(pack(t, fixture{name: "x", body: growth}, fixture{name: "y", body: growth}, fixture{name: "z", body: linear})), ErrLimit)
}

func TestActualEntryReadCap(t *testing.T) {
	raw := pack(t, fixture{name: "ignore", body: strings.Repeat("a", 8192)})
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	batch := inspection{ctx: t.Context(), collection: "set-1"}
	if n, err := batch.readEntry(z.File[0], 1, 4096); err != ErrLimit || n != 0 {
		t.Fatal("按声明大小代替实际读取上限", err)
	}
	if n, err := batch.readEntry(z.File[0], 1, 8192); err != nil || n != 8192 {
		t.Fatal("上限处未核对末尾", err)
	}
}

// 有些写入器把空目录编码成有效的空 Deflate 流。Go 的 Writer 遇到斜线会强制用 Store，
// 因此先以等长名称写入，再同时修正本地头和目录表中的名称。
func TestCompressedDirectory(t *testing.T) {
	for _, valid := range []bool{true, false} {
		var buf bytes.Buffer
		writer := zip.NewWriter(&buf)
		name := "folder_"
		header := zip.FileHeader{Name: name, Method: zip.Deflate, CompressedSize64: 2}
		header.SetMode(fs.ModeDir | 0700)
		w, err := writer.CreateRaw(&header)
		if err != nil {
			t.Fatal(err)
		}
		block := []byte{3, 0}
		if !valid {
			block[0] = 255
		}
		if _, err = w.Write(block); err != nil {
			t.Fatal(err)
		}
		w, err = writer.Create("folder/linear")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(linear)); err != nil {
			t.Fatal(err)
		}
		if err = writer.Close(); err != nil {
			t.Fatal(err)
		}
		raw := bytes.ReplaceAll(buf.Bytes(), []byte(name), []byte("folder/"))
		r, err := Inspect(t.Context(), bytes.NewReader(raw), 1)
		if valid && (err != nil || len(r.Inputs) != 1) || !valid && err != ErrFormat {
			t.Error("空目录的压缩流未核实", valid, err)
		}
	}
}
