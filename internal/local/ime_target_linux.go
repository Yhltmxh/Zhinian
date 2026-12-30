package local

import "os"

func imeRedirect(info os.FileInfo) bool { return info.Mode()&os.ModeSymlink != 0 }
