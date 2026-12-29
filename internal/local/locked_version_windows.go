package local

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// lockVersion 在同一句柄上核对访问范围、实际位置、完整内容和身份，持有期间不共享写入。
// 目录已由调用方固定。只允许目标原件共享删除，以便 ReplaceFileW 捕获实际旧版。
func lockVersion(dir *os.Root, name string, size int64, expected Baseline, access, share uint32) (result *os.File, err error) {
	longName := `\\?\` + filepath.Join(dir.Name(), name)
	p, err := windows.UTF16PtrFromString(longName)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|access, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_OPEN_NO_RECALL, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), longName)
	defer func() {
		if result == nil {
			err = errors.Join(err, f.Close())
		}
	}()
	before, err := f.Stat()
	if err != nil || before.Size() != size || !singleFile(f, before) || excludedFile(before) || before.Mode().Perm()&0200 == 0 {
		return nil, errors.Join(errUnsafe, err)
	}
	key, err := fileIdentity(f)
	if err != nil || key.id() != expected.Identity || !privateChild(f, before) {
		return nil, errors.Join(errUnsafe, err)
	}
	sum := sha256.New()
	n, err := io.Copy(sum, io.LimitReader(f, size+1))
	if err != nil || n != size || hex.EncodeToString(sum.Sum(nil)) != expected.Digest {
		return nil, errors.Join(errUnsafe, err)
	}
	after, err := dir.Lstat(name)
	if err != nil || !os.SameFile(before, after) || excludedFile(after) || !singleFile(f, after) || !privateChild(f, after) {
		return nil, errors.Join(errUnsafe, err)
	}
	actual, err := normalizedName(h)
	if err != nil || actual != longName {
		return nil, errors.Join(errUnsafe, err)
	}
	return f, nil
}

// 固定本次提交意图所在目录，复读仍须验证相邻两代与本次具体决定相符。
// 新回执会替换较旧的一代，不能用整目录的写锁阻止它落盘。
func (s *editSite) guardIntent(r replacementRecord) (err error) {
	d := s.vault.data
	parent, err := d.area("replacements", false)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, parent.Close()) }()
	if _, err := s.pin(parent); err != nil {
		return err
	}
	record, err := childDir(parent, r.Write.Operation, false)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, record.Close()) }()
	if _, err := s.pin(record); err != nil {
		return err
	}
	current, rev, err := d.readReplacement(r.Write.Operation)
	if err != nil || rev != 3 || current != r || current.State != "attempt" {
		return errors.Join(ErrDamaged, err)
	}
	return nil
}

// 最终检查时先固定暂存，再核对原件。只有暂存句柄须紧贴系统调用前释放。
// 对方仍可用另一个文件占用原名，故最终结论必须以替换后实际备份为准。
func (s *editSite) guardReplacement(r replacementRecord) (paths swapPaths, pending *os.File, err error) {
	if err := s.vault.verify(); err != nil {
		return paths, nil, err
	}
	if err := checkParent(s.work); err != nil {
		return paths, nil, errors.Join(ErrDamaged, err)
	}
	previous, err := lockVersion(s.work, "previous", r.OldSize, Baseline{Identity: r.Previous, Digest: r.Write.Before.Digest}, 0, windows.FILE_SHARE_READ)
	if err != nil {
		return paths, nil, errors.Join(ErrDamaged, err)
	}
	s.pins = append(s.pins, previous)
	proposal, err := lockVersion(s.work, "proposal", r.Size, Baseline{Identity: r.Proposal, Digest: r.Write.Digest}, 0, windows.FILE_SHARE_READ)
	if err != nil {
		return paths, nil, errors.Join(ErrDamaged, err)
	}
	s.pins = append(s.pins, proposal)
	tmp, err := lockVersion(s.work, "pending", r.Size, r.after(), 0, windows.FILE_SHARE_READ)
	if err != nil {
		return paths, nil, errors.Join(ErrDamaged, err)
	}
	defer func() {
		if pending == nil {
			err = errors.Join(err, tmp.Close())
		}
	}()
	if err := s.guardIntent(r); err != nil {
		return paths, nil, errors.Join(ErrDamaged, err)
	}
	old, err := lockVersion(s.parent, s.name, r.OldSize, r.Write.Before, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE)
	if err != nil {
		return paths, nil, errors.Join(ErrReplacementChanged, err)
	}
	s.pins = append(s.pins, old)
	paths, err = replacementPaths(s.parent, s.name, s.work, r.Capture)
	if err != nil {
		return paths, nil, errors.Join(ErrDamaged, err)
	}
	return paths, tmp, nil
}

func (s *editSite) checkHandoff(r replacementRecord) error {
	if err := missing(s.work, "actual"); err != nil {
		return errors.Join(ErrDamaged, err)
	}
	if err := missing(s.work, r.Capture); err != nil {
		return errors.Join(ErrDamaged, err)
	}
	if err := verifyHandoffFile(s.work, "pending", r.Pending, r.Size); err != nil {
		return errors.Join(ErrDamaged, err)
	}
	return verifyHandoffFile(s.parent, s.name, r.Write.Before.Identity, r.OldSize)
}

// 内容已经在禁止共享写入的句柄上核实。再次按实际名打开，只接受同一文件与权限。
func verifyHandoffFile(dir *os.Root, name, id string, size int64) (err error) {
	f, err := openListed(dir, name)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	info, err := f.Stat()
	if err != nil || info.Size() != size || !singleFile(f, info) || excludedFile(info) || info.Mode().Perm()&0200 == 0 || !privateChild(f, info) {
		return errors.Join(errUnsafe, err)
	}
	key, err := fileIdentity(f)
	if err != nil || key.id() != id {
		return errors.Join(errUnsafe, err)
	}
	return nil
}
