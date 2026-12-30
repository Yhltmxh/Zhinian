package local

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"time"
)

// ErrScanLimit 表示本轮遍历或文件读入超出限制，不能据部分结果推断文件不存在。
var ErrScanLimit = errors.New("库内文件超出本次检查范围")

// Inventory 是单个库的本机清单，不保存正文，也不提供权限。
type Inventory struct {
	// 未进入的位置只作冲突线索，不给调用方可读句柄。
	blocked []string
	folders []string
	// Files 按相对路径排序，只含常规单链接文件。
	Files []LibraryFile
	// Skipped 是未检查的目录、特殊文件或歧义名称数，不展开跳过的目录。
	Skipped int
	// Ambiguous 表示有名称冲突、硬链接等无法确认唯一身份的项。禁止靠排除法关联不同文件。
	Ambiguous bool
}

// LibraryFile 保存一次枚举核对的文件身份和所在目录。调用方不能提交任意路径。
type LibraryFile struct {
	owner    *libraryRoot
	path     string
	size     int64
	modified time.Time
	file     fileKey
	parents  string
}

// Path 返回库内相对路径，用正斜杠分段。
func (f LibraryFile) Path() string { return f.path }

// Size 返回枚举时的文件字节数，读入时仍需限制实际大小。
func (f LibraryFile) Size() int64 { return f.size }

// Inventory 在用户选择的主库中只读枚举。
func (v *Vault) Inventory(ctx context.Context) (Inventory, error) { return v.dir.Inventory(ctx) }

// ReadFile 在主库读取许可内核实当前文件。
func (v *Vault) ReadFile(ctx context.Context, f LibraryFile) ([]byte, Baseline, error) {
	return v.dir.ReadFile(ctx, f)
}

// 单库一次最多检查 20000 个条目，文件内容另行计量。超限时不返回截断的路径表。
const maxEntries = 20000

// Inventory 在已有本库读取许可内执行，只列元数据。目录无法检查时拒绝整份清单。
func (s *libraryRoot) Inventory(ctx context.Context) (Inventory, error) {
	if err := ctx.Err(); err != nil {
		return Inventory{}, err
	}
	if err := s.verify(); err != nil {
		return Inventory{}, err
	}
	var report Inventory
	left := maxEntries
	if err := s.list(ctx, s.root, "", "", 0, &left, &report); err != nil {
		return Inventory{}, err
	}
	if err := s.verify(); err != nil {
		return Inventory{}, err
	}
	slices.SortFunc(report.Files, func(a, b LibraryFile) int { return strings.Compare(a.path, b.path) })
	if err := ctx.Err(); err != nil {
		return Inventory{}, err
	}
	return report, nil
}

func readEntries(ctx context.Context, dir *os.Root, left *int) (entries []os.DirEntry, err error) {
	f, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		chunk, err := f.ReadDir(min(*left+1, 256))
		*left -= len(chunk)
		if *left < 0 {
			return nil, ErrScanLimit
		}
		entries = append(entries, chunk...)
		if err == io.EOF {
			return entries, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// 一次只下探一个已核对的普通目录。保留沿途的目录句柄，读取单个文件时按同一链重新核实。
func (s *libraryRoot) list(ctx context.Context, dir *os.Root, rel, parents string, depth int, left *int, report *Inventory) error {
	if depth > 32 {
		return ErrScanLimit
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	entries, err := readEntries(ctx, dir, left)
	if err != nil {
		return err
	}
	names := make(map[string]int, len(entries))
	for _, entry := range entries {
		names[foldedName(entry.Name())]++
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		relative := path.Join(rel, name)
		if !visibleName(name) || names[foldedName(name)] != 1 {
			if !strings.HasPrefix(name, ".") {
				report.blocked = append(report.blocked, strings.TrimRight(relative, " ."))
				report.Ambiguous = true
			}
			report.Skipped++
			continue
		}
		info, err := dir.Lstat(name)
		if err != nil {
			return err
		}
		if excludedFile(info) || !info.IsDir() && !info.Mode().IsRegular() {
			report.blocked = append(report.blocked, relative)
			report.Ambiguous = true
			report.Skipped++
			continue
		}
		if len(relative) > 4096 {
			return ErrScanLimit
		}
		if info.IsDir() {
			if strings.EqualFold(path.Ext(name), ".md") {
				report.folders = append(report.folders, relative)
			}
			if strings.EqualFold(name, "ZhinianLibraryLocks") {
				report.Skipped++
				continue
			}
			child, id, err := s.openFolder(dir, name)
			if err != nil {
				return err
			}
			if reservedDirectory(child) {
				report.blocked = append(report.blocked, relative)
				report.Skipped++
				if err := child.Close(); err != nil {
					return err
				}
				continue
			}
			err = s.list(ctx, child, relative, digest([]byte(parents+id)), depth+1, left, report)
			if err = errors.Join(err, child.Close()); err != nil {
				return err
			}
			after, err := dir.Lstat(name)
			if err != nil || !os.SameFile(info, after) {
				return errUnsafe
			}
			continue
		}
		f, key, err := s.checkedFile(dir, name, info)
		if errors.Is(err, errNotSingle) {
			report.blocked = append(report.blocked, relative)
			report.Ambiguous = true
			report.Skipped++
			continue
		}
		if err != nil {
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		report.Files = append(report.Files, LibraryFile{owner: s, path: relative, parents: parents, size: info.Size(), modified: info.ModTime(), file: key})
	}
	return nil
}

var errNotSingle = errors.New("文件不具备唯一位置")

func (s *libraryRoot) checkedFile(dir *os.Root, name string, before os.FileInfo) (*os.File, fileKey, error) {
	f, err := openListed(dir, name)
	if err != nil {
		return nil, fileKey{}, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(before, opened) || !opened.Mode().IsRegular() || excludedFile(opened) {
		return nil, fileKey{}, errors.Join(errUnsafe, err, f.Close())
	}
	if !singleFile(f, opened) {
		if err := f.Close(); err != nil {
			return nil, fileKey{}, err
		}
		return nil, fileKey{}, errNotSingle
	}
	key, err := fileIdentity(f)
	if err != nil || !key.sameMount(s.key) {
		return nil, fileKey{}, errors.Join(errUnsafe, err, f.Close())
	}
	return f, key, nil
}

// ReadFile 只允许在同一挂载内读入一项。读取前后均核对实际位置和身份，错误不返回部分正文。
func (s *libraryRoot) ReadFile(ctx context.Context, entry LibraryFile) ([]byte, Baseline, error) {
	if err := ctx.Err(); err != nil {
		return nil, Baseline{}, err
	}
	if entry.owner != s {
		return nil, Baseline{}, errUnsafe
	}
	if entry.size > SnapshotLimit {
		return nil, Baseline{}, ErrScanLimit
	}
	if err := s.verify(); err != nil {
		return nil, Baseline{}, err
	}
	body, err := s.readEntry(ctx, s.root, entry, entry.path, "")
	if err != nil {
		return nil, Baseline{}, err
	}
	if err := s.verify(); err != nil {
		return nil, Baseline{}, err
	}
	if err := ctx.Err(); err != nil {
		return nil, Baseline{}, err
	}
	return body, Baseline{Identity: entry.file.id(), Digest: digest(body)}, nil
}

func (s *libraryRoot) readEntry(ctx context.Context, dir *os.Root, entry LibraryFile, rel, parents string) (body []byte, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	name, rest, more := strings.Cut(rel, "/")
	if !visibleName(name) {
		return nil, errUnsafe
	}
	info, err := dir.Lstat(name)
	if err != nil || excludedFile(info) {
		return nil, errUnsafe
	}
	if more {
		child, id, err := s.openFolder(dir, name)
		if err != nil {
			return nil, err
		}
		if reservedDirectory(child) {
			return nil, errors.Join(errUnsafe, child.Close())
		}
		b, err := s.readEntry(ctx, child, entry, rest, digest([]byte(parents+id)))
		if err = errors.Join(err, child.Close()); err != nil {
			return nil, err
		}
		current, err := dir.Lstat(name)
		if err != nil || !os.SameFile(info, current) {
			return nil, errUnsafe
		}
		return b, nil
	}
	if parents != entry.parents || !info.Mode().IsRegular() || info.Size() != entry.size || !entry.modified.Equal(info.ModTime()) {
		return nil, errUnsafe
	}
	f, key, err := s.checkedFile(dir, name, info)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if key != entry.file {
		return nil, errUnsafe
	}
	b, err := io.ReadAll(io.LimitReader(f, entry.size+1))
	if err != nil {
		return nil, err
	}
	after, err := dir.Lstat(name)
	if err != nil || int64(len(b)) != entry.size || !os.SameFile(info, after) || !singleFile(f, after) || excludedFile(after) ||
		after.Size() != entry.size || !entry.modified.Equal(after.ModTime()) {
		return nil, errUnsafe
	}
	return b, nil
}
