// Package ime_test 离线核对雾凇试验的合成配置、两版表格和撤下条件。
package ime_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/ime"
)

// 引擎记录只覆盖合成样本。逐字节锁定数据列、空格、Tab、版本、换行与 BOM，
// 用同一夹具检验产品生成器，不能从生成器反推这里的期望。
func TestIceTablePairs(t *testing.T) {
	for _, tc := range []struct{ version, word, sound, phrase string }{
		{"1", "知年青湖", "qing hu", "知年测试短语"},
		{"2", "知年葵湖", "kui hu", "知年第二版"},
	} {
		want := map[string]string{
			"zhinian.dict.yaml":  fmt.Sprintf("# Rime dictionary\n# encoding: utf-8\n---\nname: zhinian\nversion: %q\nsort: by_weight\nuse_preset_vocabulary: false\n...\n知年\tzhi nian\t100\n%s\tzhi nian %s\t100\n", tc.version, tc.word, tc.sound),
			"zhinian_phrase.txt": "# Rime table\n# coding: utf-8\n#@/db_name\tzhinian_phrase.txt\n#@/db_type\ttabledb\n" + tc.phrase + "\tzncs\t1\n知年同码\tznhx\t1\n",
		}
		dir := filepath.Join("testdata", "v"+tc.version)
		names, err := os.ReadDir(dir)
		if err != nil || len(names) != 2 {
			t.Errorf("%s 须有且仅有两表", dir)
		}
		for name, expected := range want {
			got, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil || string(got) != expected {
				t.Errorf("%s/%s 与引擎样本不一致", dir, name)
			}
		}
	}
}

// 从两版交错录入的条目分别生成产品文件，对照独立固定的样本。
func TestIceGenerator(t *testing.T) {
	rows := []ime.Row{
		{ID: strings.Repeat("1", 32), Kind: "word", Text: "知年", Code: "zhi nian", Selected: true},
		{ID: strings.Repeat("2", 32), Kind: "phrase", Text: "知年测试短语", Code: "zncs", Selected: true},
		{ID: strings.Repeat("3", 32), Kind: "word", Text: "知年青湖", Code: "zhi nian qing hu", Selected: true},
		{ID: strings.Repeat("4", 32), Kind: "phrase", Text: "知年同码", Code: "znhx", Selected: true},
		{ID: strings.Repeat("5", 32), Kind: "word", Text: "知年", Code: "zhi nian"},
	}
	for _, version := range []uint64{1, 2, 1} {
		copyRows := slices.Clone(rows)
		if version == 2 {
			copyRows[1].Text = "知年第二版"
			copyRows[2].Text = "知年葵湖"
			copyRows[2].Code = "zhi nian kui hu"
		}
		p := ime.Preview(version, copyRows)
		if len(p.Errors) > 0 || p.Words != 2 || p.Phrases != 2 {
			t.Fatal("两版选择有误")
		}
		for name, got := range map[string]string{"zhinian.dict.yaml": p.Dictionary, "zhinian_phrase.txt": p.Table} {
			raw, err := os.ReadFile(filepath.Join("testdata", fmt.Sprintf("v%d", version), name))
			if err != nil || string(raw) != got {
				t.Fatalf("版本 %d 的 %s 与独立样本不同", version, name)
			}
		}
	}
}

// 仅比较记录中涉及的有效配置字段。JSON 夹具不交给输入法，也不猜测其他补丁的合并语义。
type projection struct {
	// Packs 按生效顺序列扩展包，九键只记新增项。
	Packs []string
	// Translators 只列影响本次短语的翻译器，九键只记增量。
	Translators []string
	// Custom 为旧短语表的引用名，空表示不涉及。
	Custom string
	// PageSize 为旧补丁指定的每页候选数，零表示未指定。
	PageSize int
	// Spelling 为旧补丁中的拼写提示设置，零表示未指定。
	Spelling int
	// Phrase 仅记录新增的独立短语配置块，未挂载时缺省。
	Phrase map[string]any
}

func TestIceConfiguration(t *testing.T) {
	var report struct {
		// Snapshots 分别固定小狼毫、引擎和雾凇快照。
		Snapshots []string
		// Bare、Mounted、Unmounted 是无补丁、试挂和撤下的同一组字段。
		Bare, Mounted, Unmounted projection
		// Patched、Merged、Removed 对照合成旧补丁，顺序同上。
		Patched, Merged, Removed projection
		// NineKeys 只记与无补丁九键相比的继承差异。
		NineKeys projection
		// Old 以连续编码索引保留的合成旧词和短语。
		Old map[string]string
	}
	raw, err := os.ReadFile("testdata/ice.json")
	if err != nil {
		t.Fatal("缺少两组雾凇版本的合成配置和撤下记录")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&report); err != nil || !json.Valid(raw) {
		t.Fatal("合成配置格式变化")
	}
	if !slices.Equal(report.Snapshots, []string{"0.17.4/1.13.1/fe40df58703cb7f0c98bdb6a9e2f62cdb1a9744d", "0.18.0/1.18.0/1b6b7d8f02889df9a7fb17e6597bcb4b3835c8f9"}) {
		t.Fatal("请复核引擎版本与快照")
	}
	bare := projection{Custom: "custom_phrase", Translators: []string{"table_translator@custom_phrase"}}
	if !reflect.DeepEqual(report.Bare, bare) || !reflect.DeepEqual(report.Unmounted, bare) {
		t.Fatal("无补丁基线或撤下结果变更")
	}
	old := projection{Packs: []string{"ice_user"}, Translators: report.Bare.Translators, Custom: "my_phrases", PageSize: 7, Spelling: 6}
	if !reflect.DeepEqual(report.Patched, old) || !reflect.DeepEqual(report.Removed, old) {
		t.Fatal("撤下未保留旧扩展包、短语表或用户设置")
	}
	want := old
	want.Packs = append(slices.Clone(old.Packs), "zhinian")
	want.Translators = append(slices.Clone(old.Translators), "table_translator@zhinian_phrase")
	want.Phrase = map[string]any{"dictionary": "", "user_dict": "zhinian_phrase", "db_class": "stabledb", "enable_completion": false, "enable_sentence": false, "initial_quality": float64(5)}
	mounted := projection{Custom: bare.Custom, Translators: want.Translators, Packs: []string{"zhinian"}, Phrase: want.Phrase}
	if !reflect.DeepEqual(report.Merged, want) || !reflect.DeepEqual(report.Mounted, mounted) {
		t.Fatal("新增项必须在末尾且不改变原有引用")
	}
	// 九键只比引擎观察到的继承差异，不据此断言能输入。
	if !reflect.DeepEqual(report.NineKeys, projection{Packs: mounted.Packs, Phrase: want.Phrase}) {
		t.Fatal("九键继承范围变化，需单独复核")
	}
	if report.Old["yunshanjue"] != "云杉珏" || report.Old["oldcode"] != "原有自定义短语" || report.Old["znlj"] == "" || report.Old["znhx"] == "" {
		t.Fatal("缺少原有候选")
	}
	for _, ver := range []string{"v1", "v2"} {
		data, err := os.ReadFile(filepath.Join("testdata", ver, "zhinian_phrase.txt"))
		if err != nil {
			t.Fatal(err)
		}
		var repeated []string
		for line := range strings.Lines(string(data)) {
			cells := strings.Split(line, "\t")
			if len(cells) == 3 && report.Old[cells[1]] != "" && report.Old[cells[1]] != cells[0] {
				repeated = append(repeated, cells[1])
			}
		}
		if !slices.Equal(repeated, []string{"znhx"}) {
			t.Fatal("应只有 znhx 与旧短语重码")
		}
	}
}

// 仅模拟独立副本的源文件与编译表是否仍占名，不能把源文件缺失当作撤下的依据。
func TestIceIsolatedCopy(t *testing.T) {
	for _, name := range []string{"zhinian.dict.yaml", "zhinian_phrase.txt", "zhinian.table.bin"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			occupied := filepath.Join(dir, name)
			if err := os.WriteFile(occupied, []byte("合成占用"), 0600); err != nil {
				t.Fatal(err)
			}
			if canTryPair(dir) {
				t.Fatal("不能覆盖同名源文件或编译表")
			}
			after, err := os.ReadFile(occupied)
			if err != nil || string(after) != "合成占用" {
				t.Fatal("原件改变")
			}
		})
	}
	for _, remove := range []string{"zhinian.dict.yaml", "zhinian_phrase.txt"} {
		dir := t.TempDir()
		if !canTryPair(dir) {
			t.Fatal("应允许在干净副本继续核对")
		}
		for _, name := range []string{"zhinian.dict.yaml", "zhinian_phrase.txt"} {
			raw, err := os.ReadFile(filepath.Join("testdata", "v1", name))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name), raw, 0600); err != nil {
				t.Fatal(err)
			}
		}
		// 已挂载后观察到旧表可以继续存在，故保留单独的占用标记。
		table := filepath.Join(dir, "zhinian.table.bin")
		if err := os.WriteFile(table, []byte("合成编译表占位"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(dir, remove)); err != nil {
			t.Fatal(err)
		}
		if canTryPair(dir) {
			t.Fatal("丢一表仍不能当成干净副本")
		}
		if _, err := os.Stat(table); err != nil {
			t.Fatal("仅移走源文件不清理编译结果")
		}
	}
}

// 只查专用临时副本，按 Windows 规则阻止同名占用。已挂载副本不适用首次试挂条件。
func canTryPair(dir string) bool {
	names, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range names {
		switch strings.ToLower(entry.Name()) {
		case "zhinian.dict.yaml", "zhinian_phrase.txt", "zhinian.table.bin", "zhinian_phrase.table.bin":
			return false
		}
	}
	return true
}
