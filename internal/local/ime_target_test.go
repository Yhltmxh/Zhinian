package local

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func imeTestDir(t *testing.T, parent, name string) string {
	t.Helper()
	dir := filepath.Join(parent, name)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func imeMount(t *testing.T, data, dir string) (*Data, *IMETarget) {
	t.Helper()
	d, err := OpenWorkspaceWithIME(data, "", "", "", dir)
	if err != nil {
		t.Fatal("挂载", err)
	}
	target, err := d.IMEDestination()
	if err != nil {
		release(t, d)
		t.Fatal("选择", err)
	}
	return d, target
}

func TestIMETargetOutsideBeforeStartup(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	base := t.TempDir()
	parent := imeTestDir(t, base, "外部")
	child := imeTestDir(t, parent, "独立词表")
	missing := filepath.Join(child, "不应创建")
	data := t.TempDir()
	cases := [][5]string{
		{data, "", "", "", missing}, {missing, "", "", "", parent},
		{parent, "", "", "", child}, {child, "", "", "", parent}, {child, "", "", "", child},
		{data, parent, "", "", child}, {data, child, "", "", parent},
		{data, "", parent, "", child}, {data, "", child, "", parent},
		{data, "", "", parent, child}, {data, "", "", child, parent},
		{data, "", "", child, child}, {data, "", "", "", "."},
	}
	for i, paths := range cases {
		if d, err := OpenWorkspaceWithIME(paths[0], paths[1], paths[2], paths[3], paths[4]); err == nil {
			release(t, d)
			t.Fatalf("允许不明确、不存在或相交的目标 %d", i)
		}
	}
	if items, err := os.ReadDir(child); err != nil || len(items) != 0 {
		t.Fatal("拒绝前写入了候选目标")
	}
	d := own(t, data)
	if target, err := d.IMEDestination(); err == nil || target != nil {
		t.Fatal("未指定目标即可导出")
	}
	release(t, d)
	d, target := imeMount(t, data, child)
	defer release(t, d)
	if target.Name() != filepath.Base(child) || !validFingerprint(target.Site().ID()) || target.Check(IMESpace{}) != nil {
		t.Fatal("合法空目标不可用")
	}
	if nested, err := OpenWorkspaceWithBackup(t.TempDir(), "", "", parent); err == nil {
		release(t, nested)
		t.Fatal("允许跨实例占用已选目标的祖先")
	}
	if _, err := d.OpenVault(parent); err == nil {
		t.Fatal("运行中可把词表挂到库内")
	}
	if entries, err := os.ReadDir(child); err != nil || len(entries) != 0 {
		t.Fatal("仅查看目标留下了文件")
	}
}

func TestIMEDuplicateLaunch(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data, dir := t.TempDir(), t.TempDir()
	d, _ := imeMount(t, data, dir)
	defer release(t, d)
	for _, tc := range []struct {
		path string
		want error
	}{{data, ErrInUse}, {t.TempDir(), ErrLibrary}, {filepath.Join(t.TempDir(), "未建"), ErrLibrary}} {
		other, err := OpenWorkspaceWithIME(tc.path, "", "", "", dir)
		if other != nil {
			release(t, other)
		}
		if !errors.Is(err, tc.want) || errors.Is(err, ErrInUse) != (tc.want == ErrInUse) {
			t.Fatal("未区分原数据根和共用目标", err)
		}
	}
}

func TestIMETargetAliases(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	base := t.TempDir()
	dir := imeTestDir(t, base, "专用")
	imeTestDir(t, dir, "子目录")
	makeAlias(t, base, "别名", dir)
	for _, path := range []string{filepath.Join(base, "别名"), filepath.Join(base, "别名", "子目录"), base + string(os.PathSeparator) + "专用" + string(os.PathSeparator) + ".."} {
		if d, err := OpenWorkspaceWithIME(t.TempDir(), "", "", "", path); err == nil {
			release(t, d)
			t.Fatal("允许别名、联接或不明确路径")
		}
	}
}

func TestIMEHistoryIdentityAndPosition(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data, base := t.TempDir(), t.TempDir()
	old := imeTestDir(t, base, "目标")
	get := func(dir string, space IMESpace) (IMESite, error) {
		t.Helper()
		d, target := imeMount(t, data, dir)
		defer release(t, d)
		return target.Site(), target.Check(space)
	}
	site, err := get(old, IMESpace{})
	if err != nil {
		t.Fatal(err)
	}
	prior := IMESpace{History: []IMESite{site}}
	if again, err := get(old, prior); err != nil || again.ID() != site.ID() {
		t.Fatal("同一目标正常重启后无法复核", err)
	}
	if _, err := get(old, IMESpace{History: prior.History, Fresh: true}); err == nil {
		t.Fatal("重建可复用原目录")
	}
	missing := IMEFolder{Operation: "E" + strings.Repeat("1", 64), Directory: strings.Repeat("2", 64)}
	if _, err := get(old, IMESpace{History: prior.History, Outputs: []IMEFolder{missing}}); err == nil {
		t.Fatal("清空后的旧目标伪装首次导出")
	}
	renamed := filepath.Join(base, "改名")
	if err := os.Rename(old, renamed); err != nil {
		t.Fatal(err)
	}
	if _, err := get(renamed, prior); err == nil {
		t.Fatal("真实身份相同、位置变化放行")
	}
	imeTestDir(t, base, "目标")
	if _, err := get(old, prior); err == nil {
		t.Fatal("同位置替换空目录绕行")
	}
	for _, dir := range []string{old, renamed} {
		if _, err := get(imeTestDir(t, dir, "空"), prior); err == nil {
			t.Fatal("原位置或改名目标的空子目录可绕行")
		}
	}
	next := imeTestDir(t, base, "新建")
	if _, err := get(next, IMESpace{History: prior.History, Fresh: true}); err != nil {
		t.Fatal("无关的空目录不应受阻", err)
	}
	if _, err := get(next, IMESpace{History: []IMESite{{}}}); err == nil {
		t.Fatal("无法核实历史目标仍可继续")
	}
	if err := os.WriteFile(filepath.Join(next, "留存.txt"), []byte("合成"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := get(next, prior); err == nil {
		t.Fatal("空目录检查被跳过")
	}
}

func TestIMEFormerParent(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	data, base := t.TempDir(), t.TempDir()
	oldParent := imeTestDir(t, base, "旧父目录")
	old := imeTestDir(t, oldParent, "原目标")
	d, target := imeMount(t, data, old)
	prior := IMESpace{History: []IMESite{target.Site()}}
	release(t, d)
	if err := os.Rename(old, filepath.Join(base, "移动")); err != nil {
		t.Fatal(err)
	}
	renamed := filepath.Join(base, "改名父目录")
	if err := os.Rename(oldParent, renamed); err != nil {
		t.Fatal(err)
	}
	imeTestDir(t, base, "旧父目录")
	for _, dir := range []string{oldParent, renamed} {
		d, target = imeMount(t, data, dir)
		if err := target.Check(prior); err == nil {
			t.Fatal("历史位置或实际祖先可冒充新目录")
		}
		release(t, d)
	}
}

func TestIMEMountBoundary(t *testing.T) {
	path := imeTestDir(t, t.TempDir(), "专用")
	// 不实际创建绑定挂载。在真实目录链上仅替换最后一级的挂载号，卷号和文件 ID 均不变。
	if _, err := imeSiteWith(path, func(file *os.File) (fileKey, error) {
		k, err := fileIdentity(file)
		if file.Name() == path {
			k.mount++
		}
		return k, err
	}); err == nil {
		t.Fatal("仅比卷和文件 ID 接受了树外挂载别名")
	}
}

func TestIMEDataAliasRacedBeforeOpen(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	base := t.TempDir()
	dest := imeTestDir(t, base, "词表")
	original := imeTestDir(t, base, "原始")
	alias := filepath.Join(base, "入口")
	makeAlias(t, base, "入口", original)
	if err := checkWorkspace(alias, dest); err != nil {
		t.Fatal(err)
	}
	// 在启动预检与真正打开数据根之间，把许可范围外的别名改指空目标。
	site, err := imeSite(dest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(alias, filepath.Join(base, "旧入口")); err != nil {
		t.Fatal(err)
	}
	makeAlias(t, base, "入口", dest)
	for _, path := range []string{alias, filepath.Join(alias, "新目录")} {
		if d, err := openCheckedWorkspace(path, "", "", "", dest, site); err == nil {
			release(t, d)
			t.Fatal("数据根换指向词表后仍可启动")
		}
		if entries, err := os.ReadDir(dest); err != nil || len(entries) != 0 {
			t.Fatal("拒绝时已经写入词表目标")
		}
	}
}
