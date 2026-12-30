package local

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 按 Windows 的单级名称限制筛选。点目录（含 .obsidian）在进入或查询属性前就排除。
// 测试卷即使能建立设备名、流名或尾部空格，也不能让它们在主机上变成另一个目标。
func visibleName(name string) bool {
	if name == "" || !utf8.ValidString(name) || strings.HasPrefix(name, ".") || strings.TrimRight(name, " .") != name ||
		strings.ContainsAny(name, "<>:\"/\\|?*") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return false
	}
	stem, _, _ := strings.Cut(name, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	if device.MatchString(stem) || stem == "CONIN$" || stem == "CONOUT$" {
		return false
	}
	switch stem {
	case "COM¹", "COM²", "COM³", "LPT¹", "LPT²", "LPT³":
		return false
	}
	return true
}

// DiscoverablePath 校验私有记录中的历史相对路径是否符合枚举的名称规则。
// 不接触文件系统，不能用它取代实际打开时的目录与文件身份核对。
func DiscoverablePath(rel string) bool {
	if len(rel) > 4096 || strings.Count(rel, "/") > 32 {
		return false
	}
	for name := range strings.SplitSeq(rel, "/") {
		if !visibleName(name) || strings.EqualFold(name, "ZhinianLibraryLocks") {
			return false
		}
	}
	return true
}

// 对同一目录内的等价名字整组跳过，不能因枚举顺序不同而取其中一个。
func foldedName(name string) string {
	return FoldName(strings.TrimRight(name, " ."))
}

// FoldName 给已发现的位置和文中名称提供一致的大小写比较键，不解析路径或授予访问权。
func FoldName(name string) string {
	return strings.Map(func(r rune) rune {
		smallest := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			smallest = min(smallest, next)
		}
		return smallest
	}, name)
}

// 锁文件的存在不能说明进程正在运行，但足以阻止把疑似旧数据根当作知识库。
func reservedDirectory(dir *os.Root) bool {
	_, err := dir.Lstat(leaseName)
	return !errors.Is(err, os.ErrNotExist)
}

// 仅检查已经解析的祖先名和数据根标志。允许单独带走旧库，不把其同级私有区一起接入。
func libraryLocation(dir string) bool {
	if _, err := os.Lstat(filepath.Join(dir, leaseName)); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	for {
		base := filepath.Base(dir)
		if strings.EqualFold(base, ".obsidian") || strings.EqualFold(base, "ZhinianLibraryLocks") {
			return false
		}
		parent := filepath.Dir(dir)
		if strings.EqualFold(base, "private") {
			if _, err := os.Lstat(filepath.Join(parent, leaseName)); !errors.Is(err, os.ErrNotExist) {
				return false
			}
		}
		if parent == dir {
			return true
		}
		dir = parent
	}
}
