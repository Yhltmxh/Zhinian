package local

import (
	"errors"
	"path/filepath"
)

// 根目录排他使用，沿途每个祖先只持共享标记。兄弟目录可以并用，
// 但不能同时把其中一个目录及其子树分别交给两个实例。
type treeLease []func() error

func (l *treeLease) close() error {
	var err error
	for i := len(*l) - 1; i >= 0; i-- {
		err = errors.Join(err, (*l)[i]())
	}
	*l = nil
	return err
}

// dir 为解析后的实际路径。所有操作不等待其他占用者，部分失败由调用方统一释放。
func (l *treeLease) parents(dir string) error {
	for {
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		if err := l.share(parent); err != nil {
			return err
		}
		dir = parent
	}
}
