package app

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

func openExportApp(t *testing.T, data, target string) *App {
	t.Helper()
	d, err := local.OpenWorkspaceWithIME(data, "", "", "", target)
	if err != nil {
		t.Fatal(err)
	}
	return New(d)
}

// 取自 internal/ime/testdata 的公开合成样本。隔离的 Windows 测试进程不需要访问源码目录。
func checkIMEFiles(t *testing.T, folder string, version uint64) {
	t.Helper()
	hashes := [...][2]string{
		{},
		{"fc091b31a8eaf7f7eb39aa7fa8776f18ce242721a8332bc433e0f9b00c1932a2", "f8b6cf7873b5ba705f1adc2e234fedd25db379f023173862c6cab9c9309f5ffe"},
		{"0638e731f8cca6a580bc7152ffe95321c5ca8178a6c69fafbeb4c5961c301301", "6c04b9eab69e4142ead68e90b31208d5be8dfd3ca70dd4acd6bf17914c699b17"},
	}
	names, err := os.ReadDir(folder)
	if err != nil || len(names) != 2 {
		t.Fatal("未发布恰好两表", err)
	}
	for i, name := range []string{"zhinian.dict.yaml", "zhinian_phrase.txt"} {
		b, err := os.ReadFile(filepath.Join(folder, name))
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != hashes[version][i] {
			t.Fatalf("版本 %d 的文件 %d 偏离离线样本", version, i)
		}
	}
}

func saveIMESamples(t *testing.T, a *App) (IMERef, IMERef) {
	t.Helper()
	saveRows(t, a, IMERef{}, syntheticRows())
	first := allowVersion(t, a, 1)
	rows := openVersion(t, a, first).Rows
	rows[1].Text = "知年第二版"
	rows[2].Text, rows[2].Code = "知年葵湖", "zhi nian kui hu"
	saveRows(t, a, first, rows)
	return first, allowVersion(t, a, 2)
}

// 单独接合生成器和文件执行者。业务入口的授权、签收和回执恢复由任务用例另验。
func TestIMEGeneratedFiles(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := t.TempDir()
	a := openExportApp(t, t.TempDir(), root)
	defer closeApp(t, a)
	defer a.Stop()
	one, two := saveIMESamples(t, a)
	target, err := a.data.IMEDestination()
	if err != nil {
		t.Fatal(err)
	}
	space := local.IMESpace{}
	ctx := t.Context()
	for i, ref := range []IMERef{one, two, one} {
		v := openVersion(t, a, ref)
		id := fmt.Sprintf("E%064x", i+1)
		p, err := target.StageIME(ctx, space, id, v.Dictionary, v.Table)
		if err != nil {
			t.Fatal(err)
		}
		if err = target.PublishIME(ctx, space, p); err != nil {
			t.Fatal(err)
		}
		space.History = []local.IMESite{target.Site()}
		space.Outputs = append(space.Outputs, p.IMEFolder)
		space.Required = []local.IMEStamp{p}
	}
	for i, version := range []uint64{1, 2, 1} {
		checkIMEFiles(t, filepath.Join(root, space.Outputs[i].Operation), version)
	}
}
