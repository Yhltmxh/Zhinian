package local

// BackupTarget 仅指向启动时选择且已独占的树外本地目录。不向页面提供路径操作。
type BackupTarget struct{ dir *libraryRoot }

// BackupDestination 重新核对本次启动配置的实际目标。没有备份默认目录。
func (d *Data) BackupDestination() (*BackupTarget, error) {
	if d.backup == nil {
		return nil, ErrLibrary
	}
	if err := d.backup.dir.verify(); err != nil {
		return nil, err
	}
	return d.backup, nil
}

// Identity 同时绑定物理目录与实际位置。移动后即使是同一目录也须重新批准。
func (b *BackupTarget) Identity() string {
	return digest([]byte("backup\x00" + b.dir.Identity() + "\x00" + b.dir.path))
}

// Name 只供用户辨认此次启动时指定目录的末级名称。
func (b *BackupTarget) Name() string { return b.dir.Name() }
