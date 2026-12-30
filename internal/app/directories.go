package app

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Yhltmxh/Zhinian/internal/library"
	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ErrDirectory 表示目录未挂载、已换位置或保护记录无法核实。
var ErrDirectory = errors.New("无法核实当前目录和保护记录")

// ErrDirectoryLimit 表示检查范围超出本次可核实的上限。
var ErrDirectoryLimit = errors.New("库内文件或保护记录超出本次检查上限")

// ErrScanning 表示另一次目录检查尚未释放读取的文本。
var ErrScanning = errors.New("已有目录检查正在进行")

// Directory 描述当前启动配置中的一个目录。不可用时不提供选择号和读权。
type Directory struct {
	// ID 只在当前策略和实际目录身份下有效，不能改作路径输入。
	ID string `json:"id,omitzero"`
	// Name 是用户可辨认的末级目录名，不含上层路径。
	Name string `json:"name,omitzero"`
	// Grant 单独标出对此根生效的阅读决定。
	Grant string `json:"grant,omitzero"`
}

// Locations 同时核对两个库，不触发正文扫描或创建目录。
type Locations struct {
	// Head 说明这次查询依据的权限修订。
	Head policy.Head `json:"head"`
	// Vault 只收主库选择。
	Vault Directory `json:"vault"`
	// Sources 对应可注释的阅读版。
	Sources Directory `json:"sources"`
}

// DirectoryCommand 由用户对单一实际目录确认阅读，不授予外发或备份权。
type DirectoryCommand struct {
	// Decision 绑定同次确认的时点与命令键。
	Decision
	// Kind 限定为 vault 或 sources。
	Kind string `json:"kind"`
	// ID 必须是当前用途对应的选择号。
	ID string `json:"id"`
}

// ScanCommand 只检查已获准的实际库，不能用 archive 的按版本读权代替。
type ScanCommand struct {
	// Kind 与选择库时一致。
	Kind string `json:"kind"`
	// ID 必须对应实际挂载。
	ID string `json:"id"`
	// Grant 撤销重授后不能沿用。
	Grant string `json:"grant"`
	// Selected 为空时仅列导航，非空则只取选定版本的正文。
	Selected string `json:"selected,omitzero"`
	// Via 仅在按链接选择时指定，防止显示后新增的同名项令跳转失去依据。
	Via *library.LinkOrigin `json:"via,omitzero"`
	// Cite 仅允许从本次所选主库原文定位一条已获准阅读的消息。
	Cite *CiteCommand `json:"cite,omitzero"`
}

// DirectoryView 限定本次查询的作用域，不提供内部版本摘要或路径访问入口。
type DirectoryView struct {
	// 扫描结束至传输接管期间还要复核目录身份和策略修订。
	head policy.Head
	kind string
	// View 提供当前文件、状态以及可选的磁盘原文。
	library.View
	// ID 与请求的目录选择号对应。
	ID string `json:"id"`
	// Grant 是实际通过判定的阅读决定。
	Grant string `json:"grant"`
	// OriginalID 仅为已选择且已核实对应版本读权的阅读版提供原话定位。
	OriginalID string `json:"originalId,omitzero"`
	// Citations 依原文顺序列出，只有所选位置可能附上原话。
	Citations []CitationLink `json:"citations,omitzero"`
	// CitationsLimited 表示超过单篇引用列表上限，不截断正文。
	CitationsLimited bool `json:"citationsLimited,omitzero"`
	// 引用实际使用的资料库，供交付前核对挂载身份。
	sourceRoot string
}

// 查询只打开已选或默认库的根。目录选择与当前数据根、用途和实际挂载一起核对。
func (a *App) location(kind, namespace string) (Directory, string) {
	var root, name string
	switch kind {
	case "vault":
		v, err := a.data.OpenVault("")
		if err != nil {
			return Directory{}, ""
		}
		root, name = v.Identity(), v.Name()
	case "sources":
		s, err := a.data.OpenSources("", false)
		if err != nil {
			return Directory{}, ""
		}
		root, name = s.Identity(), s.Name()
	default:
		return Directory{}, ""
	}
	// 授权前必须能辨认末级名。单库无法显示时不提供选择号，也不影响另一库。
	if !directoryName(name) {
		return Directory{}, ""
	}
	return Directory{ID: directoryID(kind, namespace, root), Name: name}, root
}

func directoryName(name string) bool {
	visible := func(r rune) bool { return unicode.IsGraphic(r) && !unicode.IsSpace(r) }
	return utf8.ValidString(name) && !strings.ContainsAny(name, "/\\") && strings.IndexFunc(name, unicode.IsControl) < 0 && strings.IndexFunc(name, visible) >= 0
}

func directoryID(kind, namespace, root string) string {
	if root == "" {
		return ""
	}
	return checksum([]byte("directory\x00" + namespace + "\x00" + kind + "\x00" + root))
}

// Directories 返回当前可选的目录和对应许可，不创建库或读取文件正文。
func (a *App) Directories(ctx context.Context) (Locations, error) {
	if err := ctx.Err(); err != nil {
		return Locations{}, err
	}
	status, err := a.policy.Status()
	if err != nil {
		return Locations{}, permissionError(err)
	}
	choice := func(kind string) Directory {
		d, root := a.location(kind, status.Head.Identity)
		if root != "" {
			d.Grant = status.ReadGrant("markdown", kind, root)
		}
		return d
	}
	result := Locations{Head: status.Head, Vault: choice("vault"), Sources: choice("sources")}
	if err := ctx.Err(); err != nil {
		return Locations{}, err
	}
	return result, nil
}

func validDirectory(kind, id string) bool {
	return (kind == "vault" || kind == "sources") && digestID.MatchString(id)
}

// AllowDirectory 核对本次挂载后只为该库登记本机阅读决定。
func (a *App) AllowDirectory(ctx context.Context, c DirectoryCommand) (policy.Receipt, error) {
	if !validDirectory(c.Kind, c.ID) || !commandKey.MatchString(c.RequestKey) || !digestID.MatchString(c.ExpectedIdentity) {
		return policy.Receipt{}, ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return policy.Receipt{}, ErrStopped
	}
	if a.backup != "" {
		return policy.Receipt{}, ErrBackingUp
	}
	d, root := a.location(c.Kind, c.ExpectedIdentity)
	if d.ID != c.ID {
		return policy.Receipt{}, ErrConflict
	}
	cmd := c.command(policy.Read)
	cmd.Source, cmd.Collection, cmd.Records = "markdown", c.Kind, []string{root}
	r, _, err := a.policy.Decide(ctx, cmd)
	return r, permissionError(err)
}

// 整库检查最多在内存保留当前这一批文本。等待许可、解析和文件读入都不占用任务锁。
func (a *App) startScan(ctx context.Context) (context.Context, func(), error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return nil, nil, ErrStopped
	}
	if a.backup != "" {
		return nil, nil, ErrBackingUp
	}
	if a.scan != nil {
		return nil, nil, ErrScanning
	}
	scan, cancel := context.WithCancel(ctx)
	a.scan = cancel
	return scan, func() {
		cancel()
		a.mu.Lock()
		a.scan = nil
		a.mu.Unlock()
	}, nil
}

// ScanDirectory 在同一许可修订内组织目录检查和版本跳转，交付前重新核对范围。
// 文件保护记录可更新，原文不改动。重扫遇到外改、撤权或停服不交付旧正文。
func (a *App) ScanDirectory(ctx context.Context, c ScanCommand) (DirectoryView, error) {
	if !validDirectory(c.Kind, c.ID) || !grantName.MatchString(c.Grant) || c.Selected != "" && !digestID.MatchString(c.Selected) {
		return DirectoryView{}, ErrInvalid
	}
	if via := c.Via; via != nil && (c.Selected == "" || !digestID.MatchString(via.From) || via.Number < 1 || via.Number > library.MaxLinks) {
		return DirectoryView{}, ErrInvalid
	}
	if request := c.Cite; request != nil && (c.Kind != "vault" || c.Selected == "" || c.Via != nil || request.Number < 1 || request.Number > library.MaxLinks || !grantName.MatchString(request.Grant)) {
		return DirectoryView{}, ErrInvalid
	}
	scan, done, err := a.startScan(ctx)
	if err != nil {
		return DirectoryView{}, err
	}
	defer done()
	status, err := a.policy.Status()
	if err != nil {
		return DirectoryView{}, permissionError(err)
	}
	d, root := a.location(c.Kind, status.Head.Identity)
	if d.ID == "" {
		return DirectoryView{}, ErrDirectory
	}
	if d.ID != c.ID || status.ReadGrant("markdown", c.Kind, root) != c.Grant {
		return DirectoryView{}, ErrDenied
	}
	var view library.View
	var scope string
	if c.Kind == "vault" {
		view, err = library.New(a.data, a.policy).Scan(scan, c.Grant, c.Selected, c.Via)
	} else {
		readings, readErr := a.archive.Readings(scan, c.Grant)
		if readErr != nil {
			return DirectoryView{}, directoryError(readErr)
		}
		view, scope, err = library.SourceView(scan, readings, c.Grant, c.Selected, c.Via)
	}
	if err != nil {
		return DirectoryView{}, directoryError(err)
	}
	out := DirectoryView{head: status.Head, kind: c.Kind, View: view, ID: c.ID, Grant: c.Grant}
	if scope != "" {
		out.OriginalID = a.linkOriginal(scan, status, scope)
	}
	if c.Kind == "vault" && view.Page != nil {
		if err := a.lookupCitations(scan, status, &out, c.Cite); err != nil {
			return DirectoryView{}, err
		}
	}
	current, _ := a.location(c.Kind, status.Head.Identity)
	if current.ID != d.ID || !a.sameSource(out) {
		return DirectoryView{}, ErrDirectory
	}
	head, err := a.policy.Head()
	if err != nil {
		return DirectoryView{}, permissionError(err)
	}
	if head != status.Head {
		return DirectoryView{}, ErrConflict
	}
	if err := scan.Err(); err != nil {
		return DirectoryView{}, err
	}
	return out, nil
}

// 目录读权不包含归档证据。只有两个清单均能核实且用户已允许阅读这一版时才提供跳转。
func (a *App) linkOriginal(ctx context.Context, status policy.Status, scope string) string {
	index, _, err := a.archiveIndex(ctx)
	if err != nil {
		return ""
	}
	id := catalogID(status.Head.Identity, scope)
	entry, ok := index[id]
	if !ok || entry.ref.Scope() != scope || status.ReadGrant(entry.ref.Source, entry.ref.Collection, scope) == "" {
		return ""
	}
	if _, err := a.archive.Describe(ctx, entry.ref); err != nil {
		return ""
	}
	return id
}

func directoryError(err error) error {
	switch {
	case errors.Is(err, local.ErrScanLimit):
		return ErrDirectoryLimit
	case errors.Is(err, library.ErrChanged):
		return ErrConflict
	case errors.Is(err, policy.ErrDenied), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return permissionError(err)
	}
	return ErrDirectory
}
