package library

import (
	"context"
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

// Link 从当前笔记的一处简单链接定位同库内容，不能用原文中的路径读文件。
type Link struct {
	// Text 是原链接写法，保留名称和相对路径供核对。
	Text string `json:"text"`
	// State 区分 note、attachment、missing 与 ambiguous。
	State string `json:"state"`
	// ID 仅为可唯一关联的笔记提供本次清单选择号。
	ID string `json:"id,omitzero"`
	// Path 仅展示发现的同库附件位置，不提供内容访问。
	Path string `json:"path,omitzero"`
	// Moved 表示仅通过私有记录中可核实的上一次位置找到笔记。
	Moved bool `json:"moved,omitzero"`
}

// MaxLinks 是单页可用于导航的链接条数上限，超过时保留原文。
const MaxLinks = 128

// LinkOrigin 标明从哪份原文的哪一处链接跳转。列清单、直接选择和返回时省略。
type LinkOrigin struct {
	// From 绑定开始跳转时的来源文件、位置、内容与许可。
	From string `json:"from"`
	// Number 从 1 开始计数，包括没有可用目标的条目。
	Number int `json:"number"`
}

// checkOrigin 使用本次同一份清单重算来源页，不能因为目标字节没变就继续跳转。
// 在视图副本上重建来源链接，交付时仍只带选中的目标正文。
func (v View) checkOrigin(ctx context.Context, set local.MarkdownSet, records []binding, via *LinkOrigin) error {
	if via == nil {
		return nil
	}
	if v.Page == nil || via.Number < 1 || via.Number > MaxLinks {
		return ErrChanged
	}
	selected := v.Page.ID
	for i, n := range v.Notes {
		if n.ID != via.From {
			continue
		}
		v.Page = &Page{ID: n.ID, Text: set.Files[i].Text}
		if err := v.resolveLinks(ctx, set, records); err != nil {
			return err
		}
		if via.Number <= len(v.Page.Links) {
			link := v.Page.Links[via.Number-1]
			if link.State == "note" && link.ID == selected {
				return nil
			}
		}
		break
	}
	return ErrChanged
}

// 简单名称或单行相对路径。复杂嵌套、标题锚点和代码片段保留在原文中。
// 一次取一处，避免一篇重复链接过多的笔记产生无界匹配表。
var basicLink = regexp.MustCompile(`!?(?:\[\[([^\[\]\x00\\/#|]+)\]\]|\[[^\[\]\x00]*\]\(([^()\x00\s]+)\))`)

// 相对路径只允许以明文 ./ 或 ../ 开头的移动。逐段解码一次，不能把
// 隐藏项、盘符、转义的分隔符或上级目录借路径清理转换成恰好存在的目标。
func relativeTarget(file, raw string) string {
	if strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, "#?") {
		return ""
	}
	base := file[:strings.LastIndexByte(file, '/')+1]
	for {
		switch {
		case strings.HasPrefix(raw, "../"):
			if base == "" {
				return ""
			}
			base = base[:strings.LastIndexByte(base[:len(base)-1], '/')+1]
			raw = raw[3:]
		case strings.HasPrefix(raw, "./"):
			raw = raw[2:]
		default:
			// 先判层数再拼接，深层目录下的无效链接也不能反复复制长路径。
			levels := strings.Count(raw, "/")
			if strings.Count(base, "/")+levels > 32 {
				return ""
			}
			name, err := url.PathUnescape(raw)
			if err != nil || !utf8.ValidString(name) || len(base)+len(name) > 4096 || strings.Count(name, "/") != levels || !local.DiscoverablePath(name) {
				return ""
			}
			return base + name
		}
	}
}

type linkKey struct {
	wiki  bool
	value string
}

type linkTarget struct {
	result Link
	lost   bool
}

// 仅为本页出现的目标保留候选，按目录清单一次聚合文件名、别名与原位置。
type linkIndex map[linkKey]*linkTarget

func (index linkIndex) offer(wiki bool, name string, item Link) {
	if name == "" {
		return
	}
	target := index[linkKey{wiki, local.FoldName(name)}]
	if target == nil {
		return
	}
	if item.State == "missing" {
		target.lost = true
		if target.result.State == "missing" {
			return
		}
	}
	switch {
	case target.lost:
		target.result = Link{State: "ambiguous"}
	case target.result.State == "missing":
		target.result = item
	case item.State == "note" && target.result.ID == item.ID:
		// 同一文件的名称和别名可以重复出现。新位置已匹配就不报旧位置。
		target.result.Moved = target.result.Moved && item.Moved
	default:
		target.result = Link{State: "ambiguous"}
	}
}

func (index linkIndex) note(name string, item Link) {
	if name == "" {
		return
	}
	index.offer(false, name, item)
	base := path.Base(name)
	index.offer(true, base, item)
	index.offer(true, strings.TrimSuffix(base, path.Ext(base)), item)
}

// resolveLinks 仅解析选中的原文或其来源，完全不按正文访问磁盘。
// 旧位置被占用、编号异常或多份同名时不猜测该打开哪一份。
func (v *View) resolveLinks(ctx context.Context, set local.MarkdownSet, records []binding) error {
	if v.Page == nil {
		return nil
	}
	var file string
	for _, n := range v.Notes {
		if n.ID == v.Page.ID {
			file = n.Path
			break
		}
	}
	if file == "" {
		return ErrChanged
	}
	index := make(linkIndex)
	matches, err := v.Page.findLinks(ctx, file, index)
	if err != nil || len(matches) == 0 {
		return err
	}
	for _, n := range v.Notes {
		if err := ctx.Err(); err != nil {
			return err
		}
		item := Link{State: "note", ID: n.ID}
		if n.Issue != "" {
			item = Link{State: "ambiguous"}
		}
		index.note(n.Path, item)
		for _, name := range n.Properties.Aliases {
			index.offer(true, name, item)
		}
		if n.Previous != "" && set.Obstructed(n.Previous) {
			item = Link{State: "ambiguous"}
		}
		item.Moved = item.ID != ""
		index.note(n.Previous, item)
	}
	for _, b := range records {
		if b.Missing {
			index.note(b.Path, Link{State: "missing"})
			index.note(b.Previous, Link{State: "missing"})
		}
	}
	for _, name := range set.Unavailable {
		index.note(name, Link{State: "missing"})
	}
	for _, name := range set.Attachments {
		item := Link{State: "attachment", Path: name}
		for part := range strings.SplitSeq(name, "/") {
			if blank(part) {
				item = Link{State: "missing"}
				break
			}
		}
		index.offer(false, name, item)
		index.offer(true, path.Base(name), item)
	}
	for i, target := range matches {
		item := target.result
		item.Text = v.Page.Links[i].Text
		v.Page.Links[i] = item
	}
	return ctx.Err()
}

func (p *Page) findLinks(ctx context.Context, file string, index linkIndex) ([]*linkTarget, error) {
	_, body, _ := local.SplitMarkdownHeader(p.Text)
	var matches []*linkTarget
	for line := range prose(body, 0) {
		for len(line) > 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			pos := basicLink.FindStringSubmatchIndex(line)
			if pos == nil {
				break
			}
			s := line
			line = s[pos[1]:]
			text := s[pos[0]:pos[1]]
			if len(text) > 4096 || pos[0] > 0 && (s[pos[0]-1] == '\\' || s[pos[0]-1] == '[') || strings.IndexFunc(text, unicode.IsControl) >= 0 {
				continue
			}
			key := linkKey{wiki: pos[2] >= 0}
			if key.wiki {
				// [[文字]](地址) 是带方括号的 Markdown 标签，不能当成同库双链。
				if strings.HasPrefix(line, "(") {
					_, line, _ = strings.Cut(line, ")")
					continue
				}
				key.value = s[pos[2]:pos[3]]
				if strings.TrimSpace(key.value) == "" || strings.ContainsAny(key.value, ":?*<>") {
					continue
				}
			} else {
				key.value = relativeTarget(file, s[pos[4]:pos[5]])
				if key.value == "" {
					continue
				}
			}
			if len(matches) == MaxLinks {
				p.LinksLimited = true
				return matches, nil
			}
			key.value = local.FoldName(key.value)
			if index[key] == nil {
				index[key] = &linkTarget{result: Link{State: "missing"}}
			}
			p.Links = append(p.Links, Link{Text: text})
			matches = append(matches, index[key])
		}
	}
	return matches, nil
}
