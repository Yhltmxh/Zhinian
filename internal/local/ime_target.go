package local

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// IMETarget 只代表本次启动时明确指定并独占的目录，随 Data 释放。
type IMETarget struct {
	dir  *libraryRoot
	site IMESite
}

// IMEPoint 仅用于与历史目录核对，不能据摘要打开文件。
type IMEPoint struct {
	// Directory 来自实际卷和目录的文件标识。
	Directory string `json:"directory"`
	// Position 绑定已知位置，防止改名或换入同址空目录绕过原约束。
	Position string `json:"position"`
}

// IMESite 记录一次选择时的实际目录与全部祖先。私有回执无需保留明文路径。
type IMESite struct {
	// Trail 从目标自身一直到卷根，保留旧位置与实际祖先两条依据。
	Trail []IMEPoint `json:"trail"`
	// Exact 额外绑定规范路径的原始大小写，改名不能沿用原确认。
	Exact string `json:"exact"`
}

// ID 绑定整个选择。无效或内部重复的目录链不产生编号。
func (s IMESite) ID() string {
	if !validFingerprint(s.Exact) || len(s.Trail) < 2 {
		return ""
	}
	seen := make(map[string]bool, len(s.Trail)*2)
	var raw strings.Builder
	raw.WriteString("ime-export\x00")
	raw.WriteString(s.Exact)
	for _, point := range s.Trail {
		for _, id := range []string{point.Directory, point.Position} {
			if !validFingerprint(id) || seen[id] {
				return ""
			}
			seen[id] = true
			raw.WriteString(id)
		}
	}
	return digest([]byte(raw.String()))
}

// 先从卷根逐级拒绝链接和重解析点，不能先跟随目标再判断别名是否安全。
// 每级身份用同一打开句柄取得。重新核对规范位置可识别短名和挂载别名。
func imeSite(path string) (IMESite, error) {
	return imeSiteWith(path, fileIdentity)
}

func imeSiteWith(path string, identify func(*os.File) (fileKey, error)) (IMESite, error) {
	if !filepath.IsAbs(path) || strings.HasPrefix(path, "//") {
		return IMESite{}, errUnsafe
	}
	dir, err := absoluteRoot(path)
	if err != nil {
		return IMESite{}, errUnsafe
	}
	var chain []string
	for p := dir; ; p = filepath.Dir(p) {
		chain = append(chain, p)
		if p == filepath.Dir(p) {
			break
		}
	}
	site := IMESite{Trail: make([]IMEPoint, len(chain))}
	var parent fileKey
	for i := len(chain) - 1; i >= 0; i-- {
		name := chain[i]
		info, err := os.Lstat(name)
		if err != nil || !info.IsDir() || i != len(chain)-1 && directoryRedirected(info) {
			return IMESite{}, errUnsafe
		}
		f, err := os.Open(name)
		if err != nil {
			return IMESite{}, errUnsafe
		}
		actual, err := f.Stat()
		key, keyErr := identify(f)
		if errors.Join(err, keyErr, f.Close()) != nil || !os.SameFile(info, actual) {
			return IMESite{}, errUnsafe
		}
		// 同卷绑定挂载可以隐藏实际祖先。开发卷和 Windows 均只接受从卷根连续的目录链。
		if i != len(chain)-1 && !parent.sameMount(key) {
			return IMESite{}, errUnsafe
		}
		parent = key
		site.Trail[i] = IMEPoint{Directory: key.id(), Position: digest([]byte(strings.ToUpper(name)))}
	}
	canonical, err := resolveDir(dir)
	if err != nil || !strings.EqualFold(canonical, dir) {
		return IMESite{}, errUnsafe
	}
	site.Exact = digest([]byte(canonical))
	if site.ID() == "" {
		return IMESite{}, errUnsafe
	}
	return site, nil
}

// IMEDestination 重新核对启动时的目标。未配置时不探测默认位置。
func (d *Data) IMEDestination() (*IMETarget, error) {
	if d.imeExport == nil || d.imeExport.verify() != nil {
		return nil, ErrLibrary
	}
	return d.imeExport, nil
}

// 创建数据目录或锁文件之前按已解析的位置再查，避免预检后由别名或绑定挂载换入目标。
func (t *IMETarget) checkDataPath(dir string, creating bool) error {
	if err := t.checkBinding(); err != nil {
		return err
	}
	if creating && dir == filepath.Dir(dir) {
		return nil
	}
	current, err := imeSite(dir)
	if err != nil || containsIMEPoint(current.Trail, t.site.Trail[0]) || !creating && containsIMEPoint(t.site.Trail, current.Trail[0]) {
		return errUnsafe
	}
	return nil
}

func (t *IMETarget) verify() error {
	if err := t.checkBinding(); err != nil {
		return err
	}
	return t.dir.verify()
}

func (t *IMETarget) checkBinding() error {
	actual, err := imeSite(t.dir.selected)
	if err != nil || actual.ID() != t.site.ID() || t.dir.Identity() != actual.Trail[0].Directory {
		return errUnsafe
	}
	return nil
}

// Site 返回用于私有签收的独立副本。不能把调用方传回的副本当成当前现场。
func (t *IMETarget) Site() IMESite {
	return IMESite{Exact: t.site.Exact, Trail: slices.Clone(t.site.Trail)}
}

// Name 是供配对用户辨认的目标末级名，不用作路径输入。
func (t *IMETarget) Name() string { return t.dir.Name() }

// IMEFolder 只引用已签收任务及其产生的目录，目录名由本地执行者生成。
type IMEFolder struct {
	// Operation 为 E 和 64 个小写十六进制字符。
	Operation string `json:"operation"`
	// Directory 是本次新建目录的实际身份。
	Directory string `json:"directory"`
}

func validIMEOperation(id string) bool {
	return len(id) == 65 && id[0] == 'E' && validFingerprint(id[1:])
}

func (f IMEFolder) temporary() string { return "." + f.Operation + ".part" }

// IMESpace 由应用从已核实的历史签收及成品回执构造，不接受浏览器提交。
type IMESpace struct {
	// History 包含所有原目标，已撤权和未决的目标也不能丢弃。
	History []IMESite
	// Outputs 只列本目标有发布回执的版本目录。完整性还须按权核对对应两表。
	Outputs []IMEFolder
	// Required 为本次已获读权的上次发布和可选部署基准，暂存前核查，发布时持有原件。
	Required []IMEStamp
	// Fresh 为真时连完全相同的旧目标也不可复用。
	Fresh bool
}

func containsIMEPoint(trail []IMEPoint, other IMEPoint) bool {
	for _, p := range trail {
		if p.Directory == other.Directory || p.Position == other.Position {
			return true
		}
	}
	return false
}

// Check 在选择和确认时核对同一目标。新目标必须为空，旧目标仅容纳已知成品目录。
func (t *IMETarget) Check(space IMESpace) error { return t.check(space, nil) }

// 签收后的本次暂存是唯一例外。先验历史关系再列出直属名称，不遍历陌生目录或打开未知内容。
func (t *IMETarget) check(space IMESpace, stage *IMEFolder) error {
	return t.checkBeforeMove(space, stage, nil)
}

// Windows 已持有独占改名句柄时不能按原名再打开暂存目录。仍查原件身份及全部直属名称。
func (t *IMETarget) checkBeforeMove(space IMESpace, stage *IMEFolder, held *os.File) error {
	if err := t.verify(); err != nil {
		return err
	}
	if !imeStreams(t.dir.handle, true) {
		return errUnsafe
	}
	id := t.site.ID()
	existing := false
	for _, old := range space.History {
		prior := old.ID()
		if prior == "" {
			return errUnsafe
		}
		if prior == id && !space.Fresh {
			existing = true
			continue
		}
		if containsIMEPoint(old.Trail, t.site.Trail[0]) || containsIMEPoint(t.site.Trail, old.Trail[0]) {
			return errUnsafe
		}
	}
	if !existing && len(space.Outputs) != 0 {
		return errUnsafe
	}
	allowed := make(map[string]string, len(space.Outputs)+1)
	add := func(name string, f IMEFolder) bool {
		if !validIMEOperation(f.Operation) || !validFingerprint(f.Directory) || allowed[name] != "" {
			return false
		}
		allowed[name] = f.Directory
		return true
	}
	for _, folder := range space.Outputs {
		if !add(folder.Operation, folder) {
			return errUnsafe
		}
	}
	if stage != nil && (!add(stage.temporary(), *stage) || allowed[stage.Operation] != "") {
		return errUnsafe
	}
	names, err := imeNames(t.dir.root, len(allowed))
	if err != nil {
		return err
	}
	for _, name := range names {
		expected := allowed[name]
		if expected == "" {
			return errUnsafe
		}
		if held != nil && stage != nil && name == stage.temporary() {
			key, err := fileIdentity(held)
			if err != nil || key.id() != expected || !key.sameMount(t.dir.key) || !imeStreams(held, true) {
				return errUnsafe
			}
		} else if err := t.matchDirectory(name, expected); err != nil {
			return err
		}
		delete(allowed, name)
	}
	return nil
}

// 只取预期数量加一项，有多余条目就停止。用名称核对大小写，不跟随陌生链接。
func imeNames(root *os.Root, count int) ([]string, error) {
	f, err := root.Open(".")
	if err != nil {
		return nil, errUnsafe
	}
	names, err := f.Readdirnames(count + 1)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	if errors.Join(err, f.Close()) != nil || len(names) != count {
		return nil, errUnsafe
	}
	return names, nil
}

func (t *IMETarget) matchDirectory(name, id string) error {
	before, err := t.dir.root.Lstat(name)
	if err != nil || !before.IsDir() || excludedFile(before) {
		return errUnsafe
	}
	f, err := openDirectory(t.dir.root, name)
	if err != nil {
		return errUnsafe
	}
	info, statErr := f.Stat()
	key, keyErr := fileIdentity(f)
	ok := statErr == nil && keyErr == nil && key.sameMount(t.dir.key) && key.id() == id && os.SameFile(info, before) && privateAccess(f, info) && imeStreams(f, true)
	if f.Close() != nil || !ok {
		return errUnsafe
	}
	return nil
}
