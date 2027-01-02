package local

import "os"

func directoryRedirected(info os.FileInfo) bool { return info.Mode()&os.ModeSymlink != 0 }
