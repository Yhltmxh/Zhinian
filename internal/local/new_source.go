package local

import (
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"os"
	"path"
)

// ErrSourceConflict 表示目标、父目录或暂存身份不符。不得删除或用相同字节接管。
var ErrSourceConflict = errors.New("资料文件已改变或归属不明，未覆盖任何文件")

// UnusedWrite 只在确认从未登记过此操作号时返回真。映射丢失不能另起意图覆盖旧记录。
// 调用方必须持有同一数据根的提交锁，并在检查后立即保存初始业务映射。
func (d *Data) UnusedWrite(operation string) bool {
	_, err := d.savedCreation(operation)
	return errors.Is(err, os.ErrNotExist)
}

// SourceWrite 是归档模块冻结的单个新建意图。参数必须从已签收的证据构造。
type SourceWrite struct {
	// Operation 每个目标独立生成，恢复时沿用同一标识。
	Operation string `json:"operation"`
	// Root 记录当时的资料库身份，不接受本机路径。
	Root string `json:"root"`
	// Record 是已批准原文版本的摘要，不能用会话标题替代。
	Record string `json:"record"`
	// Path 仅允许程序生成的两级目录和 Markdown 文件名，以正斜杠分隔。
	Path string `json:"path"`
	// Alongside 非空时只能在指定已发布操作的原目录内新增文件，两层目录都不得补建。
	Alongside string `json:"alongside,omitzero"`
}

// Baseline 是发布后实际复读的文件基线，不是权限或所有权凭据。
type Baseline struct {
	// Identity 标识当时的单个常规文件，拒绝同字节的其他文件。
	Identity string `json:"identity"`
	// Digest 覆盖文件的完整字节，含空白与换行。
	Digest string `json:"digest"`
}

// creation 只表示此前没有目标的新建。快照三代依次为意图、暂存完毕、回执。
type creation struct {
	// Schema 区分文件协议，其他操作的意图不可用于新建。
	Schema int `json:"schema"`
	// Create 由本机归档方提交，包含目标和原文业务引用，先于暂存落盘。
	Create SourceWrite `json:"create"`
	// Digest 在意图阶段冻结全部新字节。
	Digest string `json:"digest"`
	// Size 限制后续复读字节数。
	Size int64 `json:"size"`
	// Folder 固定目标父级身份。意图登记时目录可以尚未创建。
	Folder string `json:"folder"`
	// Temp 在专用私有区排他生成。未登记身份的残留件不能按文件名认领或删除。
	Temp string `json:"temp"`
	// File 是暂存时核实的文件身份，正常同卷改名后保持不变。
	File string `json:"file"`
	// Done 只在复读目标并核对暂存已消失后置为真。
	Done bool `json:"done"`
	// Decision 绑定复读发布现场时使用的决定，重放不得换成另一个决定。
	Decision string `json:"decision,omitzero"`
}

func (c creation) baseline() Baseline { return Baseline{Identity: c.File, Digest: c.Digest} }

func (s *Sources) saveCreation(c creation, prior uint64) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = s.data.SaveSnapshot("writes", c.Create.Operation, prior, b)
	return err
}

// 以业务请求和现场回执相互印证。记录受损或同号改参时绝不重新签意图。
func (s *Sources) creation(w SourceWrite, body []byte) (creation, error) {
	if !w.valid(s) || len(body) == 0 || len(body) > SnapshotLimit {
		return creation{}, errUnsafe
	}
	if err := s.verify(); err != nil {
		return creation{}, err
	}
	return s.data.readCreation(w, body)
}

// ErrMoveUnknown 表示已有暂存身份却无法证明它仍在原处。未核对目标前不能当作未发布。
var ErrMoveUnknown = errors.New("暂存现场改变，文件发布尚待核对")

// Publication 只核对私有回执和暂存身份，不打开资料库或读取暂存正文。
// 空决定不能据以重写目标，ErrMoveUnknown 还须持保存许可复查现场。
func (d *Data) Publication(w SourceWrite, body []byte) (Baseline, string, error) {
	c, err := d.readCreation(w, body)
	if errors.Is(err, os.ErrNotExist) || err == nil && c.File == "" {
		return Baseline{}, "", nil
	}
	if err != nil {
		return Baseline{}, "", err
	}
	if !c.Done {
		if !d.stagingPresent(c) {
			return Baseline{}, "", ErrMoveUnknown
		}
		return Baseline{}, "", nil
	}
	return c.baseline(), c.Decision, nil
}

// 进度核对和改名前均须确认暂存身份。拒绝被替换的同名文件和不再私有的区域。
func (d *Data) stagingPresent(c creation) (present bool) {
	area, err := d.area("staging", false)
	if err != nil {
		return false
	}
	defer func() {
		if area.Close() != nil {
			present = false
		}
	}()
	info, err := area.Lstat(c.Temp)
	if err != nil || !info.Mode().IsRegular() || info.Size() != c.Size {
		return false
	}
	f, err := area.Open(c.Temp)
	if err != nil {
		return false
	}
	opened, statErr := f.Stat()
	key, err := fileIdentity(f)
	valid := statErr == nil && err == nil && key.id() == c.File && os.SameFile(info, opened) && singleFile(f, opened) && privateChild(f, opened)
	return f.Close() == nil && valid
}

// MatchesPublication 仅核对已登记的发布回执、完成决定和业务基线，不打开用户文件。
// 改名或删除阅读版不影响曾经完成的事实，缺失或矛盾的回执不能据此补写。
func (d *Data) MatchesPublication(w SourceWrite, baseline Baseline, decision string, body []byte) bool {
	c, err := d.readCreation(w, body)
	return err == nil && c.Done && c.Decision == decision && c.baseline() == baseline
}

func (d *Data) readCreation(w SourceWrite, body []byte) (creation, error) {
	c := creation{Schema: 1, Create: w, Digest: digest(body), Size: int64(len(body))}
	saved, err := d.savedCreation(w.Operation)
	if err != nil {
		return c, err
	}
	if saved.Create != w || saved.Digest != c.Digest || saved.Size != c.Size {
		return creation{}, ErrSourceConflict
	}
	return saved, nil
}

// 重放和同目录新建都依赖原始意图与实际回执，不能只看路径或目录名称。
func (d *Data) savedCreation(operation string) (creation, error) {
	snap, err := d.ReadSnapshot("writes", operation)
	if errors.Is(err, os.ErrNotExist) && d.sourceAttempt(operation, creation{}, false) != nil {
		// 不能让调用方再把错误匹配为首次创建。
		return creation{}, ErrDamaged
	}
	if err != nil {
		return creation{}, err
	}
	var saved creation
	if json.Unmarshal(snap.Body, &saved, json.RejectUnknownMembers(true)) != nil ||
		saved.Create.Operation != operation || saved.Schema != 1 {
		return creation{}, ErrSourceConflict
	}
	if saved.Done && !allowedName(saved.Decision) || !saved.Done && saved.Decision != "" {
		return creation{}, ErrDamaged
	}
	switch snap.Revision {
	case 1:
		if saved.File != "" || saved.Temp != "" || saved.Done {
			return creation{}, ErrDamaged
		}
	case 2, 3:
		if len(saved.Folder) != 64 || len(saved.File) != 64 || !allowedName(saved.Temp) || saved.Done != (snap.Revision == 3) {
			return creation{}, ErrDamaged
		}
	default:
		return creation{}, ErrDamaged
	}
	if err := d.sourceAttempt(operation, saved, false); err != nil {
		return creation{}, ErrDamaged
	}
	return saved, nil
}

func missing(dir *os.Root, name string) error {
	_, err := dir.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return ErrSourceConflict
}

// 先核对目标尚不存在。若父目录已存在，还要在创建临时件前再次比对。
func (s *Sources) plan(c *creation) error {
	dir, id, err := s.folder(c.Create, false)
	if err == nil {
		err = errors.Join(missing(dir.Root, path.Base(c.Create.Path)), dir.Close())
		if err != nil {
			return err
		}
		c.Folder = id
	} else if c.Create.Alongside != "" {
		return errors.Join(ErrSourceConflict, err)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return s.saveCreation(*c, 0)
}

// StageNew 在持有提交锁且已核对保存授权时登记意图，在库外同卷暂存。不能据此报告成功。
// 调用方在恢复时传回同一组参数。失败时不删除身份未明的临时件。
func (s *Sources) StageNew(w SourceWrite, body []byte) (err error) {
	c, err := s.creation(w, body)
	if errors.Is(err, os.ErrNotExist) {
		err = s.plan(&c)
	}
	if err != nil {
		return err
	}
	if c.File != "" {
		_, err = s.finish(c, "")
		return err
	}
	dir, id, err := s.folder(w, c.Folder == "")
	if err != nil {
		return err
	}
	if c.Folder != "" && c.Folder != id {
		return errors.Join(ErrSourceConflict, dir.Close())
	}
	if err = errors.Join(missing(dir.Root, path.Base(w.Path)), dir.Close()); err != nil {
		return err
	}
	c.Folder = id
	area, err := s.data.area("staging", true)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, area.Close()) }()
	c.Temp = "S" + rand.Text()
	f, err := area.OpenFile(c.Temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	key, err := fileIdentity(f)
	info, statErr := f.Stat()
	if err != nil || statErr != nil || key.volume != s.key.volume || !singleFile(f, info) || !privateChild(f, info) {
		return errors.Join(errUnsafe, err, statErr, f.Close())
	}
	c.File = key.id()
	if err = writeAndClose(f, body); err != nil {
		return err
	}
	if err = syncDirectory(area); err != nil {
		return err
	}
	proof, err := proofOf(area, c.Temp, c.Size, true)
	if err != nil || proof != c.baseline() {
		return errors.Join(ErrSourceConflict, err)
	}
	return s.saveCreation(c, 1)
}

// PublishNew 只在归档方重核授权、取消及版本后调用。不得替换已存在的文件。
// 返回错误时重读意图与现场，不能据错误码判定目标没有发布。
func (s *Sources) PublishNew(w SourceWrite, body []byte, decision string) (Baseline, error) {
	if !allowedName(decision) {
		return Baseline{}, errUnsafe
	}
	c, err := s.creation(w, body)
	if err != nil {
		return Baseline{}, err
	}
	if c.File == "" {
		return Baseline{}, ErrDamaged
	}
	return s.finish(c, decision)
}

// finish 在暂存复核与实际发布时执行同一套核对。已改名但尚未落回执的操作只补记录。
func (s *Sources) finish(c creation, decision string) (b Baseline, err error) {
	dir, id, err := s.folder(c.Create, false)
	if err != nil {
		return b, errors.Join(ErrSourceConflict, err)
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	if id != c.Folder {
		return b, ErrSourceConflict
	}
	name := path.Base(c.Create.Path)
	if c.Done {
		return s.confirm(c, dir.Root, name, "")
	}
	area, err := s.data.area("staging", false)
	if err != nil {
		return b, errors.Join(ErrSourceConflict, err)
	}
	defer func() { err = errors.Join(err, area.Close()) }()
	if decision != "" {
		if err := s.data.sourceAttempt(c.Create.Operation, c, true); err != nil {
			return b, err
		}
	}
	if _, err := dir.Lstat(name); err == nil {
		// 同内容的另一份文件不能充当本次发布，暂存仍在也不能判成功。
		if missing(area, c.Temp) != nil {
			return b, ErrSourceConflict
		}
		return s.confirm(c, dir.Root, name, decision)
	} else if !errors.Is(err, os.ErrNotExist) {
		return b, err
	}

	ready, err := proofOf(area, c.Temp, c.Size, true)
	if err != nil || ready != c.baseline() {
		return b, errors.Join(ErrSourceConflict, err)
	}
	if decision == "" {
		return b, nil
	}
	return s.publishReady(c, dir, area, decision)
}

// 暂存内容已核实。只有实际发布路径会从这里进入排他改名和回执提交。
func (s *Sources) publishReady(c creation, dir *sourceFolder, area *os.Root, decision string) (b Baseline, err error) {
	name := path.Base(c.Create.Path)
	// 暂存复读可能很慢。交接时再核对实际私有区、原始意图和增量所依赖的首份回执。
	if err := dir.hold(s.data.private); err != nil {
		return b, errors.Join(ErrSourceConflict, err)
	}
	if err := dir.hold(area); err != nil {
		return b, errors.Join(ErrSourceConflict, err)
	}
	if saved, err := s.data.savedCreation(c.Create.Operation); err != nil || saved != c {
		return b, errors.Join(ErrSourceConflict, err)
	}
	if expected, err := s.originalFolder(c.Create); err != nil || expected != "" && expected != c.Folder {
		return b, ErrSourceConflict
	}
	if err := exactName(dir.Root, name); err != nil {
		return b, err
	}
	if !s.data.stagingPresent(c) {
		return b, ErrSourceConflict
	}
	if err := s.verify(); err != nil || !stillChild(s.data.private, "staging", area) || !dir.inPlace(s, c.Create) {
		return b, errors.Join(ErrSourceConflict, err)
	}
	if err := moveNew(area, c.Temp, dir.Root, name); err != nil {
		if errors.Is(err, os.ErrExist) {
			return b, ErrSourceConflict
		}
		return b, err
	}
	if err := errors.Join(syncDirectory(dir.Root), syncDirectory(area), missing(area, c.Temp)); err != nil {
		return b, err
	}
	return s.confirm(c, dir.Root, name, decision)
}

// 写回执前再次从库根进入，确保同名目录没有被交换，且目标就是当时核准的暂存文件。
func (s *Sources) confirm(c creation, dir *os.Root, name, decision string) (Baseline, error) {
	target, err := proofOf(dir, name, c.Size, false)
	if err != nil || target != c.baseline() {
		return Baseline{}, errors.Join(ErrSourceConflict, err)
	}
	current, id, err := s.folder(c.Create, false)
	if err != nil {
		return Baseline{}, errors.Join(ErrSourceConflict, err)
	}
	if err = current.Close(); err != nil {
		return Baseline{}, err
	}
	if id != c.Folder {
		return Baseline{}, ErrSourceConflict
	}
	if decision != "" {
		c.Done = true
		c.Decision = decision
		if err := s.saveCreation(c, 2); err != nil {
			return Baseline{}, err
		}
	}
	return target, nil
}
