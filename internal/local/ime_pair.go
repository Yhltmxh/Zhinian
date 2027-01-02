package local

import (
	"context"
	"errors"
	"os"
	"slices"
)

const (
	imeDictionary = "zhinian.dict.yaml"
	imeTable      = "zhinian_phrase.txt"
	// 容纳千行四字节短语及其短码，也限制恢复时可按记录读回的长度。
	imeFileLimit = 2 << 20
)

// IMEFile 仅记录一份文件的核对依据，不能从记录中取出正文或路径。
type IMEFile struct {
	// File 标识独立新建的文件，内容相同也不能换入另一份。
	File string `json:"file"`
	// Size 是实际写入并回读的字节数。
	Size int64 `json:"size"`
	// Digest 是完整文件的 SHA-256，仅留在私有记录中。
	Digest string `json:"digest"`
}

func (f IMEFile) valid() bool {
	return validFingerprint(f.File) && validFingerprint(f.Digest) && f.Size > 0 && f.Size <= imeFileLimit
}

// IMEStamp 标识一次已回读的整对文件。改名前由签收方保存，不能据此推断已经发布。
type IMEStamp struct {
	// IMEFolder 固定任务号与仅为本批新建的目录。
	IMEFolder
	// Target 绑定整个目标目录链。
	Target string `json:"target"`
	// Dictionary 只对应词典。
	Dictionary IMEFile `json:"dictionary"`
	// Table 只对应短语表。
	Table IMEFile `json:"table"`
}

// Valid 核对保存的标识和范围。实际文件由 VerifyIME 另行核对。
func (p IMEStamp) Valid() bool {
	return validIMEOperation(p.Operation) && validFingerprint(p.Target) && validFingerprint(p.Directory) &&
		p.Dictionary.valid() && p.Table.valid() && p.Dictionary.File != p.Table.File && p.Directory != p.Dictionary.File && p.Directory != p.Table.File
}

// StageIME 仅在应用已签收并复核本批许可后调用。两份均同步、关闭并回读后才返回发布依据。
// 中途故障可能留下私有暂存，不用猜测的身份清理，也不在此处重试。
func (t *IMETarget) StageIME(ctx context.Context, space IMESpace, operation, dictionary, table string) (IMEStamp, error) {
	return t.stageIME(ctx, space, operation, dictionary, table, writeAndClose)
}

func (t *IMETarget) stageIME(ctx context.Context, space IMESpace, operation, dictionary, table string, write func(syncWriter, []byte) error) (result IMEStamp, err error) {
	if !validIMEOperation(operation) || len(dictionary) == 0 || len(table) == 0 || len(dictionary) > imeFileLimit || len(table) > imeFileLimit {
		return IMEStamp{}, errUnsafe
	}
	if err = ctx.Err(); err != nil {
		return IMEStamp{}, err
	}
	if err = t.Check(space); err != nil {
		return IMEStamp{}, err
	}
	release, err := t.holdReceipts(ctx, space)
	if err != nil {
		return IMEStamp{}, err
	}
	if err = release(); err != nil {
		return IMEStamp{}, err
	}
	if err = missing(t.dir.root, operation); err != nil {
		return IMEStamp{}, err
	}
	p := IMEStamp{IMEFolder: IMEFolder{Operation: operation}, Target: t.site.ID()}
	handle, err := createIMEStage(t.dir, p.temporary())
	if err != nil {
		return IMEStamp{}, err
	}
	defer func() {
		err = errors.Join(err, handle.Close())
		if err != nil {
			result = IMEStamp{}
		}
	}()
	key, err := fileIdentity(handle)
	if err != nil || !key.sameMount(t.dir.key) {
		return IMEStamp{}, errors.Join(errUnsafe, err)
	}
	p.Directory = key.id()
	dir, err := t.pairDirectory(p.temporary(), p.Directory)
	if err != nil {
		return IMEStamp{}, err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	if _, err = imeNames(dir, 0); err != nil {
		return IMEStamp{}, err
	}
	put := func(name, text string) (IMEFile, error) {
		if err := ctx.Err(); err != nil {
			return IMEFile{}, err
		}
		if err := t.check(space, &p.IMEFolder); err != nil {
			return IMEFile{}, err
		}
		out, err := createPrivateOutput(dir, name)
		if err != nil {
			return IMEFile{}, err
		}
		info, statErr := out.Stat()
		key, keyErr := fileIdentity(out)
		if statErr != nil || keyErr != nil || !key.sameMount(t.dir.key) || !singleFile(out, info) || !privateChild(out, info) || info.Size() != 0 {
			return IMEFile{}, errors.Join(errUnsafe, statErr, keyErr, out.Close())
		}
		if err := errors.Join(ctx.Err(), t.matchDirectory(p.temporary(), p.Directory)); err != nil {
			return IMEFile{}, errors.Join(err, out.Close())
		}
		b := []byte(text)
		f := IMEFile{File: key.id(), Size: int64(len(b)), Digest: digest(b)}
		return f, write(out, b)
	}
	if p.Dictionary, err = put(imeDictionary, dictionary); err != nil {
		return IMEStamp{}, err
	}
	if p.Table, err = put(imeTable, table); err != nil {
		return IMEStamp{}, err
	}
	if err = errors.Join(ctx.Err(), syncDirectory(dir), syncDirectory(t.dir.root)); err != nil {
		return IMEStamp{}, err
	}
	if err = t.check(space, &p.IMEFolder); err != nil {
		return IMEStamp{}, err
	}
	return p, t.inspectIME(ctx, p, p.temporary())
}

// 先按名称核目录，再核打开后的实际句柄。两个检查点间同名目录可能已换入。
func (t *IMETarget) pairDirectory(name, id string) (*os.Root, error) {
	if err := t.matchDirectory(name, id); err != nil {
		return nil, err
	}
	dir, err := openPrivateName(t.dir.root, name, false)
	if err != nil {
		return nil, err
	}
	f, err := openDirectory(dir, ".")
	if err != nil {
		return nil, errors.Join(err, dir.Close())
	}
	k, err := fileIdentity(f)
	if err = errors.Join(err, f.Close()); err != nil || !k.sameMount(t.dir.key) || k.id() != id {
		return nil, errors.Join(errUnsafe, err, dir.Close())
	}
	return dir, nil
}

func pairNames(dir *os.Root) error {
	names, err := imeNames(dir, 2)
	if err != nil || !slices.Contains(names, imeDictionary) || !slices.Contains(names, imeTable) {
		return errors.Join(errUnsafe, err)
	}
	return nil
}

// 查询、发布和恢复只接受这两份原件。关闭或删除后将对应字段清空，避免二次释放。
type imePair struct {
	dir         *os.Root
	dict, table *os.File
}

func (pair *imePair) closeFiles() error {
	var err error
	if pair.dict != nil {
		err = pair.dict.Close()
		pair.dict = nil
	}
	if pair.table != nil {
		err = errors.Join(err, pair.table.Close())
		pair.table = nil
	}
	return err
}

func (pair *imePair) close() error {
	err := pair.closeFiles()
	if pair.dir != nil {
		err = errors.Join(err, pair.dir.Close())
		pair.dir = nil
	}
	return err
}

type imeUse int

const (
	inspectIME imeUse = iota
	publishIME
	discardIME
)

func (t *IMETarget) lockPair(ctx context.Context, p IMEStamp, name string, use imeUse) (result *imePair, err error) {
	if !p.Valid() || p.Target != t.site.ID() {
		return nil, errUnsafe
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if err = t.verify(); err != nil {
		return nil, err
	}
	dir, err := t.pairDirectory(name, p.Directory)
	if err != nil {
		return nil, err
	}
	pair := &imePair{dir: dir}
	defer func() {
		if result == nil {
			err = errors.Join(err, pair.close())
		}
	}()
	if err = pairNames(dir); err != nil {
		return nil, err
	}
	open := func(filename string, id IMEFile) (*os.File, error) {
		before := Baseline{Identity: id.File, Digest: id.Digest}
		return guardIMEOutput(dir, filename, id.Size, before, use)
	}
	if pair.dict, err = open(imeDictionary, p.Dictionary); err != nil {
		return nil, err
	}
	if pair.table, err = open(imeTable, p.Table); err != nil {
		return nil, err
	}
	if !imeStreams(pair.dict, false) || !imeStreams(pair.table, false) || !imeOriginalFile(pair.dict) || !imeOriginalFile(pair.table) {
		return nil, errUnsafe
	}
	if err = errors.Join(pairNames(dir), t.matchDirectory(name, p.Directory), ctx.Err()); err != nil {
		return nil, err
	}
	return pair, nil
}

func (t *IMETarget) inspectIME(ctx context.Context, p IMEStamp, name string) error {
	pair, err := t.lockPair(ctx, p, name, inspectIME)
	if err != nil {
		return err
	}
	return pair.close()
}

// VerifyIME 只按本次已获准的回执复查成品目录及完整两表，不能仅凭目录存在判定发布成功。
func (t *IMETarget) VerifyIME(ctx context.Context, p IMEStamp) error {
	return t.inspectIME(ctx, p, p.Operation)
}

func (t *IMETarget) lockStage(ctx context.Context, space IMESpace, p IMEStamp, use imeUse) (*imePair, error) {
	if !p.Valid() || p.Target != t.site.ID() {
		return nil, errUnsafe
	}
	if err := t.check(space, &p.IMEFolder); err != nil {
		return nil, err
	}
	pair, err := t.lockPair(ctx, p, p.temporary(), use)
	if err != nil {
		return nil, err
	}
	if err = t.check(space, &p.IMEFolder); err != nil {
		return nil, errors.Join(err, pair.close())
	}
	return pair, nil
}

// 先核对调用方给出的上次回执顺序和可选基准。Windows 在改名期间保留旧件的禁止写入句柄。
// 只复核本次获准的版本，不能因同在一个目标下就读取全部历史词表。
func (t *IMETarget) holdReceipts(ctx context.Context, space IMESpace) (func() error, error) {
	if len(space.Outputs) == 0 && len(space.Required) == 0 {
		return func() error { return nil }, nil
	}
	if len(space.Outputs) == 0 || len(space.Required) < 1 || len(space.Required) > 2 || space.Outputs[len(space.Outputs)-1] != space.Required[0].IMEFolder {
		return nil, errUnsafe
	}
	var held []*imePair
	release := func() error {
		var err error
		for _, pair := range held {
			err = errors.Join(err, pair.close())
		}
		return err
	}
	for _, receipt := range space.Required {
		if !slices.Contains(space.Outputs, receipt.IMEFolder) {
			return nil, errors.Join(errUnsafe, release())
		}
		pair, err := t.lockPair(ctx, receipt, receipt.Operation, inspectIME)
		if err != nil {
			return nil, errors.Join(err, release())
		}
		held = append(held, pair)
	}
	return release, nil
}

// 禁止共享写入的句柄不能阻止旁边出现第三项。系统交接前后另核有读权的原目录。
func (t *IMETarget) checkReceipts(ctx context.Context, space IMESpace) error {
	for _, p := range space.Required {
		if err := t.VerifyIME(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

// PublishIME 在撤销共用的提交锁内核对本批现场，整目录一次排他改名。
// 出错时也可能已经改名。只能按原发布意图核对，不能自动重发。
func (t *IMETarget) PublishIME(ctx context.Context, space IMESpace, p IMEStamp) (err error) {
	pair, err := t.lockStage(ctx, space, p, publishIME)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, pair.close()) }()
	release, err := t.holdReceipts(ctx, space)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, release()) }()
	err = pair.dir.Close()
	pair.dir = nil
	if err != nil {
		return err
	}
	if err = t.finishIMEDirectory(ctx, space, p, pair, publishIME); err != nil {
		return err
	}
	if err = syncDirectory(t.dir.root); err != nil {
		return err
	}
	space.History = append(slices.Clone(space.History), t.Site())
	space.Outputs = append(slices.Clone(space.Outputs), p.IMEFolder)
	space.Fresh = false
	if err = t.Check(space); err != nil {
		return err
	}
	if err = t.checkReceipts(ctx, space); err != nil {
		return err
	}
	return t.VerifyIME(ctx, p)
}

// DiscardIME 只清理本次完整、已核准且尚未发布的暂存。缺失、混入、无法核实均保留现场。
// 返回成功才能证明本次未发布，不因找不到成品就自动重试。
func (t *IMETarget) DiscardIME(ctx context.Context, space IMESpace, p IMEStamp) (err error) {
	pair, err := t.lockStage(ctx, space, p, discardIME)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, pair.close()) }()
	if err = ctx.Err(); err != nil {
		return err
	}
	err = pair.dir.Close()
	pair.dir = nil
	if err != nil {
		return err
	}
	if err = t.finishIMEDirectory(ctx, space, p, pair, discardIME); err != nil {
		return err
	}
	return errors.Join(syncDirectory(t.dir.root), t.Check(space))
}
