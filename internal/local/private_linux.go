package local

import (
	"errors"
	"os"
	"syscall"
)

func singleFile(_ *os.File, fi os.FileInfo) bool {
	stat, ok := fi.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1 && fi.Mode().IsRegular()
}

func syncDirectory(root *os.Root) error {
	f, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func privateChild(_ *os.File, fi os.FileInfo) bool {
	stat, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return false
	}
	return fi.IsDir() && fi.Mode().Perm() == 0700 || fi.Mode().IsRegular() && fi.Mode().Perm() == 0600
}
