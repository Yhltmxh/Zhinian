package app

import (
	"context"
	"slices"

	"github.com/Yhltmxh/Zhinian/internal/library"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// IMENoteList 只接受已挂载主库的选择和当前目录读权。
type IMENoteList struct {
	// ID 从 Directories 取得，不能指定目录路径。
	ID string `json:"id"`
	// Read 是该库的阅读决定，不授予任何字段用途。
	Read string `json:"read"`
}

// IMENoteName 只用于用户辨认一篇笔记，不作为挑词输入。
type IMENoteName struct {
	// ID 对应本次目录阅读许可下的文件版本。
	ID string `json:"id"`
	// Path 只在列表展示库内相对位置。
	Path string `json:"path"`
}

// IMENotes 只列主库内可选择的文件，不返回导航属性和正文。
type IMENotes struct {
	// Head 使旧页在目录读权变化时放弃整份清单。
	Head policy.Head `json:"head"`
	// Items 依库内相对位置排列。
	Items []IMENoteName `json:"items"`
	// 交付前再次核对实际挂载和原始许可修订。
	root string
	head policy.Head
}

// ListIMENotes 按用户请求执行一次主库发现，沿用整份保护记录。交付前调用 ConfirmDelivery。
func (a *App) ListIMENotes(ctx context.Context, q IMENoteList) (IMENotes, error) {
	v, err := a.ScanDirectory(ctx, ScanCommand{Kind: "vault", ID: q.ID, Grant: q.Read})
	if err != nil {
		return IMENotes{}, err
	}
	list := IMENotes{Head: v.head, root: v.ID, head: v.head}
	for _, n := range v.Notes {
		list.Items = append(list.Items, IMENoteName{ID: n.ID, Path: n.Path})
	}
	return list, nil
}

// IMENote 只定位一篇已发现的主库笔记，不接受正文或路径。
type IMENote struct {
	// Note 由主库按实际位置、身份、字节和阅读许可生成。
	Note string `json:"note"`
	// Read 为该次主库阅读决定，换授权后须重选。
	Read string `json:"read"`
}

// IMEFieldRef 同时固定属性位置和已确认的词条用途，不携带原文。
type IMEFieldRef struct {
	// ID 是一项显式标题或标签的选择号。
	ID string `json:"id"`
	// Grant 仅授权这一项在本地用于词条整理。
	Grant string `json:"grant"`
}

// IMEMaterials 记录单篇笔记的选择。字段按标题、标签原序排列。
type IMEMaterials struct {
	// IMENote 固定原件和目录读权。
	IMENote
	// Fields 不得重复、跨篇或借用另一项的许可。
	Fields []IMEFieldRef `json:"fields"`
}

// IMEFieldPermit 是允许一个已看过的属性用于词条整理的独立决定。
type IMEFieldPermit struct {
	// Decision 只针对当前策略修订。
	Decision
	// IMENote 与本次查看属性时相同。
	IMENote
	// Field 不能指定正文、推断标题或跳过项。
	Field string `json:"field"`
}

// IMEFields 展示可勾选的全部显式属性或仅展示获准的选中项。交付前须再调用 ConfirmDelivery。
type IMEFields struct {
	// Head 为读取本批字段时的授权身份及修订。
	Head policy.Head `json:"head"`
	// Note 供页面拒绝旧笔记的迟到响应。
	Note string `json:"note"`
	// Fields 在预览时只含选中项，不含未选字段或文件名。
	Fields []library.WordField `json:"fields"`
	// Simulation 只有在隔离试用实例中预览指定的两个合成字段时才为真。
	Simulation bool `json:"simulation,omitzero"`
	// 只在后台核对本次版本，避免用可变的返回切片重建授权。
	selection IMEMaterials
	head      policy.Head
}

func (a *App) pinIMENote(ctx context.Context, q IMENote) (*library.WordSource, error) {
	a.imePin.Lock()
	defer a.imePin.Unlock()
	return a.pinOne(ctx, q)
}

// 已持有 imePin。批准字段或结果时持有至该决定返回，避免本次决定中止同键请求的定位。
func (a *App) pinOne(ctx context.Context, q IMENote) (*library.WordSource, error) {
	if !digestID.MatchString(q.Note) || !grantName.MatchString(q.Read) {
		return nil, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// 固定失败可能要记入主库保护表，和整库扫描一样避开备份。
	scan, done, err := a.startScan(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	s, err := library.New(a.data, a.policy).PinWordSource(scan, q.Read, q.Note)
	if err != nil {
		return nil, directoryError(err)
	}
	return s, nil
}

// IMENoteFields 仅按主库读权列出可选文字和跳过原因，不授予用途或生成候选。失联处理同 PinWordSource。
func (a *App) IMENoteFields(ctx context.Context, q IMENote) (IMEFields, error) {
	return a.imeFields(ctx, IMEMaterials{IMENote: q})
}

// AllowIMEField 由用户逐项决定，原键重交只核对原决定，不会恢复已撤销的授权。
func (a *App) AllowIMEField(ctx context.Context, c IMEFieldPermit) (policy.Receipt, error) {
	if !digestID.MatchString(c.Field) || !commandKey.MatchString(c.RequestKey) || !digestID.MatchString(c.ExpectedIdentity) {
		return policy.Receipt{}, ErrInvalid
	}
	a.imePin.Lock()
	defer a.imePin.Unlock()
	s, err := a.pinOne(ctx, c.IMENote)
	if err != nil {
		return policy.Receipt{}, err
	}
	defer s.Close()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return policy.Receipt{}, ErrStopped
	}
	if a.backup != "" {
		return policy.Receipt{}, ErrBackingUp
	}
	r, err := s.AllowField(ctx, c.command(policy.Read), c.Field)
	return r, permissionError(err)
}

// PreviewIMENote 从原件复核有序选择，不信任页面所见的文字或目录导航信息。失联处理同 PinWordSource。
func (a *App) PreviewIMENote(ctx context.Context, q IMEMaterials) (IMEFields, error) {
	if len(q.Fields) == 0 || len(q.Fields) > 65 {
		return IMEFields{}, ErrInvalid
	}
	q.Fields = slices.Clone(q.Fields)
	return a.imeFields(ctx, q)
}

// 按原件顺序只前进一次，重复、错序、跳过项和跨笔记字段都无法补齐选择。
func (s IMEMaterials) selected(fields []library.WordField) ([]library.WordField, error) {
	var out []library.WordField
	for _, f := range fields {
		if len(out) == len(s.Fields) {
			break
		}
		ref := s.Fields[len(out)]
		if f.ID == "" || f.ID != ref.ID {
			continue
		}
		if f.Grant == "" || f.Grant != ref.Grant {
			return nil, ErrDenied
		}
		out = append(out, f)
	}
	if len(out) != len(s.Fields) {
		return nil, ErrConflict
	}
	return out, nil
}

// 目录读取和挑词用途分别核对。只在页面主动选取时允许查看未获词条用途的选项。
func (a *App) imeFields(ctx context.Context, q IMEMaterials) (IMEFields, error) {
	status, err := a.policy.Status()
	if err != nil {
		return IMEFields{}, permissionError(err)
	}
	s, err := a.pinIMENote(ctx, q.IMENote)
	if err != nil {
		return IMEFields{}, err
	}
	defer s.Close()
	fields := s.Fields(status)
	if len(q.Fields) > 0 {
		fields, err = q.selected(fields)
		if err != nil {
			return IMEFields{}, err
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return IMEFields{}, ErrStopped
	}
	if err := a.checkFields(ctx, s, status.Head, fields, len(q.Fields) > 0); err != nil {
		return IMEFields{}, err
	}
	return IMEFields{Head: status.Head, Note: q.Note, Fields: fields, Simulation: len(q.Fields) > 0 && a.sampleFields(fields), selection: q, head: status.Head}, nil
}

// 未选项只按主库读权交付给用户。预览还须逐个核对固定的词条用途。
func (a *App) checkFields(ctx context.Context, s *library.WordSource, h policy.Head, fields []library.WordField, selected bool) error {
	if !selected {
		fields = nil
	}
	unlock, err := a.policy.AcquireReads(ctx, h, wordReads(s, fields))
	if err != nil {
		return permissionError(err)
	}
	defer unlock()
	if !s.Valid() {
		return ErrConflict
	}
	return ctx.Err()
}

// 笔记在编码期间也可外改。先在短锁外只读该篇，再将原始选择与待交付内容逐项比对。
func (a *App) deliverFields(ctx context.Context, v IMEFields) error {
	if v.Head != v.head || v.Note != v.selection.Note {
		return ErrDenied
	}
	s, err := a.pinIMENote(ctx, v.selection.IMENote)
	if err != nil {
		return err
	}
	defer s.Close()
	status, err := a.policy.Status()
	if err != nil {
		return permissionError(err)
	}
	if status.Head != v.head {
		return ErrDenied
	}
	fields := s.Fields(status)
	selected := len(v.selection.Fields) > 0
	if selected {
		fields, err = v.selection.selected(fields)
		if err != nil {
			return err
		}
	}
	if v.Simulation != (selected && a.sampleFields(fields)) || !slices.Equal(v.Fields, fields) {
		return ErrConflict
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return ErrStopped
	}
	return a.checkFields(ctx, s, v.head, fields, selected)
}

func wordReads(s *library.WordSource, fields []library.WordField) []policy.Access {
	wants := []policy.Access{s.Directory()}
	for _, f := range fields {
		wants = append(wants, policy.Access{Action: policy.Read, Source: "ime-note", Collection: f.Kind, Record: f.ID, Grant: f.Grant})
	}
	return wants
}
