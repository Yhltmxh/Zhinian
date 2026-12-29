package library

import (
	"encoding/json/v2"
	"errors"
	"io/fs"
	"path"
	"regexp"
	"strings"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

// book 只保存身份和保护事实。标题、领域、路径查询表和正文从磁盘重新取得。
type book struct {
	// Schema 限定当前可核实的私有格式。
	Schema int `json:"schema"`
	// Root 是本次挂载的目录身份。不能从另一份库移用基线。
	Root string `json:"root"`
	// Files 包括已失联的记录，不能因本次扫描缺项而删除。
	Files []binding `json:"files"`
}

var fileHash = regexp.MustCompile(`^[0-9a-f]{64}$`)
var bindingID = regexp.MustCompile(`^[A-Z2-7]{26,96}$`)

func notePath(p string) bool {
	return local.DiscoverablePath(p) && strings.EqualFold(path.Ext(p), ".md")
}

func validBase(b local.Baseline) bool {
	return fileHash.MatchString(b.Identity) && fileHash.MatchString(b.Digest)
}

// 空保护只允许出现在助手回执与文件连续相符、没有失联或身份疑点的记录上。
func (b binding) valid() bool {
	if !bindingID.MatchString(b.Key) || !validBase(b.Seen) || b.Stable != "" && !noteID.MatchString(b.Stable) ||
		!notePath(b.Path) || b.Previous != "" && !notePath(b.Previous) ||
		b.Written != (local.Baseline{}) && !validBase(b.Written) {
		return false
	}
	switch b.Issue {
	case "", "duplicate", "identity", "uncertain", "possible":
	default:
		return false
	}
	switch b.Protection {
	case "manual", "unknown", "identity", "missing", "edited":
		return true
	case "":
		return !b.Missing && b.Issue == "" && b.Written == b.Seen
	}
	return false
}

// 缺失时只允许从人工保护重新发现。损坏或版本未知时保留证据，不能据此重新登记归属。
func (l *Library) loadBook(root string) (book, uint64, error) {
	snap, err := l.data.ReadSnapshot("library", "L"+root)
	if errors.Is(err, fs.ErrNotExist) {
		return book{Schema: 1, Root: root}, 0, nil
	}
	var b book
	if err != nil || json.Unmarshal(snap.Body, &b, json.RejectUnknownMembers(true)) != nil ||
		b.Schema != 1 || b.Root != root || len(b.Files) == 0 {
		return book{}, 0, ErrUnavailable
	}
	keys := make(map[string]bool, len(b.Files))
	seen := make(map[string]bool, len(b.Files))
	for _, f := range b.Files {
		if !f.valid() || keys[f.Key] || seen[f.Seen.Identity] {
			return book{}, 0, ErrUnavailable
		}
		keys[f.Key], seen[f.Seen.Identity] = true, true
	}
	return b, snap.Revision, nil
}
