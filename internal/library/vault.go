package library

import (
	"context"
	"encoding/json/v2"
	"errors"
	"slices"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// ErrUnavailable 表示无法取得可核实的文件或私有记录。不能据此重建或覆盖。
var ErrUnavailable = errors.New("文件或保护记录暂时无法核实，请检查目录和文件占用后重试")

// ErrChanged 表示所选文件版本已经失效，需要重新查看清单。
var ErrChanged = errors.New("文件或位置已变化，请重新检查")

// Library 是本机主库的业务入口，持有与其他模块共用的权限和私有区。
type Library struct {
	data   *local.Data
	policy *policy.Policy
}

// New 仅装配实例，不访问用户目录。
func New(data *local.Data, p *policy.Policy) *Library { return &Library{data: data, policy: p} }

// Note 是已获准列出的单个 Markdown 文件，不含可作为写入凭据的基线。
type Note struct {
	// ID 限定本次许可、当前路径和文件版本，变动后须重新选择。
	ID string `json:"id"`
	// Path 是当前实际相对路径，不接受据此提交本机路径。
	Path string `json:"path"`
	// Previous 在确认移动后保留旧库内位置，供用户核对。
	Previous string `json:"previous,omitzero"`
	// Properties 是本次从原文提取的定位线索。
	Properties Metadata `json:"properties"`
	// Protection 说明整份保护的原因。空值只表示基线连续，不是写入许可。
	Protection string `json:"protection,omitzero"`
	// Issue 表示重号、身份改变或迁移仍待核实，未核实时不得据此关联。
	Issue string `json:"issue,omitzero"`
}

// View 是一次完整检查的可读结果。文件变动和权限修订均能使旧结果失效。
type View struct {
	// Notes 只列当前实际可读的 UTF-8 Markdown。
	Notes []Note `json:"notes"`
	// Attachments 统计其他可定位的常规文件，不读取其内容。
	Attachments int `json:"attachments"`
	// Skipped 统计忽略项、超限或非 UTF-8 的文件，不展开未进入的目录。
	Skipped int `json:"skipped"`
	// Missing 是私有映射中未在本次检查确认的位置数，不能推断用户删除了文件。
	Missing int `json:"missing"`
	// Page 仅在明确选择仍可读的版本时返回原文。
	Page *Page `json:"page,omitzero"`
}

// Page 是选定的磁盘阅读内容，保留可见批注与原有换行。
type Page struct {
	// ID 与同一 View 内的当前文件对应。
	ID string `json:"id"`
	// Text 为磁盘的原始 UTF-8 文本。按纯文本展示，不加载其中的资源。
	Text string `json:"text"`
	// Links 只关联本次扫描可见的同库目标，不产生外部 URL。
	Links []Link `json:"links,omitzero"`
	// LinksLimited 表示超出单篇导航上限，磁盘原文仍完整可读。
	LinksLimited bool `json:"linksLimited,omitzero"`
}

// Scan 在用户授予的主库阅读范围内重建清单并更新私有保护记录，不更改原文。
// selected 留空只返回导航信息。via 非空还需复核来源。版本或跳转失效仍先记录外改。
// 无法核实许可、文件或保护记录时不交付部分结果。
func (l *Library) Scan(ctx context.Context, grant, selected string, via *LinkOrigin) (View, error) {
	if !l.policy.BoundTo(l.data) {
		return View{}, policy.ErrDenied
	}
	vault, err := l.data.OpenVault("")
	if err != nil {
		return View{}, ErrUnavailable
	}
	want := policy.Access{Action: policy.Read, Source: "markdown", Collection: "vault", Record: vault.Identity(), Grant: grant}
	scan, done, err := l.policy.BeginScan(ctx, want)
	if err != nil {
		return View{}, err
	}
	defer done()
	b, revision, err := l.loadBook(want.Record)
	if err != nil {
		return View{}, err
	}
	set, err := vault.Markdown(scan)
	if err != nil {
		return View{}, scanError(scan, err)
	}
	view, current, err := present(scan, set, vault.Identity(), grant, selected)
	if err != nil {
		return View{}, err
	}
	next := reconcile(b.Files, current, set)
	view.locate(next, current)
	if err := view.resolveLinks(scan, set, next); err != nil {
		return View{}, err
	}
	originErr := view.checkOrigin(scan, set, next, via)
	var body []byte
	if !slices.Equal(b.Files, next) {
		b.Files = next
		body, err = json.Marshal(b)
		if err != nil {
			return View{}, ErrUnavailable
		}
		if !b.fits(len(body)) {
			return View{}, local.ErrScanLimit
		}
	}
	// 重新核对许可后只提交保护事实。即使浏览者选的是过期位置，也应记住已发现的外改。
	unlock, err := l.policy.Acquire(scan, want)
	if err != nil {
		return View{}, err
	}
	defer unlock()
	if _, err := l.data.OpenVault(""); err != nil {
		return View{}, ErrUnavailable
	}
	if err := l.commitBook(want.Record, revision, body); err != nil {
		return View{}, err
	}
	if selected != "" && view.Page == nil {
		return View{}, ErrChanged
	}
	if err := scan.Err(); err != nil {
		return View{}, err
	}
	if originErr != nil {
		return View{}, originErr
	}
	return view, nil
}

// 目录导航与后续逐文件复核共用同一版本号。仅凭文件名、标题或字节相同都不能认领原件。
func noteSelection(grant, root, rel string, base local.Baseline) string {
	return wordDigest(grant, root, rel, base.Identity+base.Digest)
}

// 清单与原文共用同一批文件。选择号只能用于该目录、该次许可下的这一版本。
func present(ctx context.Context, set local.MarkdownSet, root, grant, selected string) (View, []observation, error) {
	view := View{Skipped: set.Skipped, Attachments: len(set.Attachments)}
	current := make([]observation, 0, len(set.Files))
	for _, f := range set.Files {
		if err := ctx.Err(); err != nil {
			return View{}, nil, err
		}
		properties := metadata(f.Path, f.Text)
		current = append(current, observation{path: f.Path, base: f.Base, meta: properties})
		id := noteSelection(grant, root, f.Path, f.Base)
		view.Notes = append(view.Notes, Note{ID: id, Path: f.Path, Properties: properties})
		if id == selected {
			view.Page = &Page{ID: id, Text: f.Text}
		}
	}
	return view, current, nil
}

// 只回传可行动的错误，不向页面暴露底层绝对路径与系统信息。
func scanError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, local.ErrScanLimit) {
		return local.ErrScanLimit
	}
	return ErrUnavailable
}

// 私有记录按首次发现顺序保存，展示跟随磁盘清单的当前路径顺序。
func (v *View) locate(records []binding, current []observation) {
	byFile := make(map[string]binding, len(current))
	for _, b := range records {
		if b.Missing {
			v.Missing++
		} else {
			byFile[b.Seen.Identity] = b
		}
	}
	for i, file := range current {
		b := byFile[file.base.Identity]
		n := &v.Notes[i]
		n.Previous, n.Protection, n.Issue = b.Previous, b.Protection, b.Issue
	}
}
