package library

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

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
}

// Scan 在用户授予的主库阅读范围内重建清单。selected 留空仅返回导航信息。
func (l *Library) Scan(ctx context.Context, grant, selected string) (View, error) {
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
	view, current, err := discover(scan, vault, grant, selected)
	if err != nil {
		return View{}, err
	}
	next := reconcile(b.Files, current)
	view.locate(next, current)
	var body []byte
	if !slices.Equal(b.Files, next) {
		b.Files = next
		body, err = json.Marshal(b)
		if err != nil || len(body) > local.SnapshotLimit {
			return View{}, ErrUnavailable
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
	if body != nil {
		if _, err := l.data.SaveSnapshot("library", "L"+want.Record, revision, body); err != nil {
			return View{}, ErrUnavailable
		}
	}
	if selected != "" && view.Page == nil {
		return View{}, ErrChanged
	}
	if err := scan.Err(); err != nil {
		return View{}, err
	}
	return view, nil
}

// 本次可检查的 Markdown 原字节合计最多 128 MiB。单个超大文件不读，整库超限不交付部分清单。
func discover(ctx context.Context, vault *local.Vault, grant, selected string) (View, []observation, error) {
	files, err := vault.Inventory(ctx)
	if err != nil {
		return View{}, nil, scanError(ctx, err)
	}
	view := View{Skipped: files.Skipped}
	var current []observation
	remaining := int64(128 << 20)
	for _, f := range files.Files {
		if err := ctx.Err(); err != nil {
			return View{}, nil, err
		}
		if !strings.EqualFold(path.Ext(f.Path()), ".md") {
			view.Attachments++
			continue
		}
		if f.Size() > local.SnapshotLimit {
			view.Skipped++
			continue
		}
		remaining -= f.Size()
		if remaining < 0 {
			return View{}, nil, local.ErrScanLimit
		}
		raw, base, err := vault.ReadFile(ctx, f)
		if err != nil {
			return View{}, nil, scanError(ctx, err)
		}
		if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
			view.Skipped++
			continue
		}
		text := string(raw)
		properties := metadata(f.Path(), text)
		current = append(current, observation{path: f.Path(), base: base, meta: properties})
		sum := sha256.Sum256([]byte(grant + "\x00" + vault.Identity() + "\x00" + f.Path() + "\x00" + base.Identity + base.Digest))
		id := hex.EncodeToString(sum[:])
		view.Notes = append(view.Notes, Note{ID: id, Path: f.Path(), Properties: properties})
		if id == selected {
			view.Page = &Page{ID: id, Text: text}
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
