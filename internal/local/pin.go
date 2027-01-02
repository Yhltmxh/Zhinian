package local

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"strings"
)

// PinnedMarkdown 只供建立它的操作在本次交接前核对原件。单个调用者持有并在交接或放弃时 Close。
// 不提供文件操作或授权。Windows 同时固定各级目录和文件，Linux 仅供无并发外改的隔离开发卷。
type PinnedMarkdown struct {
	vault *libraryRoot
	// 每个目录同时持有受限根与防移动句柄。最后一个句柄属于文件。
	dirs    []*os.Root
	handles []*os.File
	names   []string
	before  os.FileInfo
	change  string
	// 仅在核对实际文件身份与整版字节后形成，不接受外部填入的版本号。
	version string
}

// Close 逆序释放本次交接的句柄，重复调用无效。关闭后不能再用旧凭据交付。
func (p *PinnedMarkdown) Close() error {
	var err error
	for i := len(p.handles) - 1; i >= 0; i-- {
		err = errors.Join(err, p.handles[i].Close())
	}
	for i := len(p.dirs) - 1; i > 0; i-- {
		err = errors.Join(err, p.dirs[i].Close())
	}
	p.handles, p.dirs = nil, nil
	return err
}

// Change 返回固定文件的状态变更标记。仅用于废止已颁发的选择，不能代替内容与身份核验。
func (p *PinnedMarkdown) Change() string { return p.change }

// Version 在持有原件期间提供库、位置、文件身份、字节和状态标记的联合摘要。
// 只供本次交接核实对应版本，不能证明阅读或其他用途获准。
func (p *PinnedMarkdown) Version(root string) string {
	if !p.Valid() || p.vault.Identity() != root {
		return ""
	}
	return p.version
}

// Valid 在交接点检查受控句柄仍对应当前挂载、原路径和唯一文件。只能在释放前调用。
// Linux 开发卷再查状态变更时间，不能以此代替 Windows 的独占写删保护。
func (p *PinnedMarkdown) Valid() bool {
	if p == nil || len(p.handles) == 0 || p.before == nil || p.vault.verify() != nil {
		return false
	}
	for i, f := range p.handles {
		held, err := f.Stat()
		if err != nil || excludedFile(held) {
			return false
		}
		now, err := p.dirs[i].Lstat(p.names[i])
		if err != nil || !os.SameFile(held, now) || excludedFile(now) {
			return false
		}
		if i == len(p.handles)-1 {
			return singleFile(f, held) && held.Size() == p.before.Size() && held.ModTime().Equal(p.before.ModTime()) && p.change != "" && pinnedChange(f, held) == p.change
		}
		if !held.IsDir() || !sameDirectory(p.dirs[i+1], held) {
			return false
		}
	}
	return false
}

// PinMarkdown 只核对库所有者已经定位的原件，拒绝链接、别名、同址换入和字节变化。
// 调用方在授权短锁外读取，交接点再核对策略与 Valid，不能跨操作或跨进程复用。
func (v *Vault) PinMarkdown(ctx context.Context, rel string, expected Baseline) (pin *PinnedMarkdown, text string, err error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if !DiscoverablePath(rel) || !strings.EqualFold(path.Ext(rel), ".md") || !validFingerprint(expected.Identity) || !validFingerprint(expected.Digest) || v.dir.verify() != nil {
		return nil, "", errUnsafe
	}
	p := &PinnedMarkdown{vault: v.dir, dirs: []*os.Root{v.dir.root}, names: strings.Split(rel, "/")}
	defer func() {
		if pin == nil {
			err = errors.Join(err, p.Close())
		}
	}()
	left := maxEntries
	for i, name := range p.names {
		dir := p.dirs[i]
		// 只枚举同级名称，不递归扫描其他文件。与发现阶段一样，拒绝大小写或尾部空格歧义。
		entries, err := readEntries(ctx, dir, &left)
		if err != nil {
			return nil, "", err
		}
		found := false
		for _, e := range entries {
			if foldedName(e.Name()) == foldedName(name) {
				if e.Name() != name || found {
					return nil, "", errUnsafe
				}
				found = true
			}
		}
		if !found {
			return nil, "", errUnsafe
		}
		info, err := dir.Lstat(name)
		if err != nil || excludedFile(info) {
			return nil, "", errUnsafe
		}
		if i < len(p.names)-1 {
			if !info.IsDir() {
				return nil, "", errUnsafe
			}
			guard, err := openDirectory(dir, name)
			if err != nil {
				return nil, "", errUnsafe
			}
			p.handles = append(p.handles, guard)
			child, id, err := v.dir.openFolder(dir, name)
			if err != nil {
				return nil, "", errUnsafe
			}
			p.dirs = append(p.dirs, child)
			key, err := fileIdentity(guard)
			if err != nil || key.id() != id || reservedDirectory(child) {
				return nil, "", errUnsafe
			}
			continue
		}
		if !info.Mode().IsRegular() || info.Size() > SnapshotLimit {
			return nil, "", errUnsafe
		}
		f, err := openPinnedFile(dir, name)
		if err != nil {
			return nil, "", errUnsafe
		}
		p.handles = append(p.handles, f)
		p.before, err = f.Stat()
		if err != nil || !os.SameFile(info, p.before) || !p.before.Mode().IsRegular() || p.before.Size() > SnapshotLimit {
			return nil, "", errUnsafe
		}
		p.change = pinnedChange(f, p.before)
		if !p.Valid() {
			return nil, "", errUnsafe
		}
		key, err := fileIdentity(f)
		if err != nil || !key.sameMount(v.dir.key) || key.id() != expected.Identity {
			return nil, "", errUnsafe
		}
		raw, err := io.ReadAll(io.LimitReader(f, p.before.Size()+1))
		if err != nil || int64(len(raw)) != p.before.Size() || digest(raw) != expected.Digest || !p.Valid() {
			return nil, "", errUnsafe
		}
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		p.version = digest([]byte(strings.Join([]string{v.Identity(), rel, key.id(), expected.Digest, p.change}, "\x00")))
		return p, string(raw), nil
	}
	return nil, "", errUnsafe
}
