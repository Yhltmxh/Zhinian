package local

// Vault 固定主库的受限目录。资料库的新建接口不适用于主库。
type Vault struct{ *libraryRoot }

// OpenVault 只挂载已有主库。空路径复用已选目录，首次默认数据根内的 vault。
// 不在库内建立锁文件或目录，成功后随 Data 一同关闭。
func (d *Data) OpenVault(path string) (*Vault, error) {
	d.libraryMu.Lock()
	defer d.libraryMu.Unlock()
	if d.vault != nil {
		if err := d.vault.recheck(path); err != nil {
			return nil, err
		}
		return d.vault, nil
	}
	root, err := d.openLibrary("vault", path, false)
	if err != nil {
		return nil, err
	}
	d.vault = &Vault{root}
	return d.vault, nil
}
