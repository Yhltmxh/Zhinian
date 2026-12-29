package library

import (
	"context"

	"github.com/Yhltmxh/Zhinian/internal/archive"
)

// SourceView 从本次获准的资料库检查结果构造纯文本导航。归属与保护均由 archive 判定。
// 跳转时通过 via 核对来源。有选中项时另返回仅供应用层复核的发布范围，不能据此访问私有原话。
func SourceView(ctx context.Context, readings archive.Readings, grant, selected string, via *LinkOrigin) (View, string, error) {
	if len(readings.Set.Files) != len(readings.Marks) {
		return View{}, "", ErrUnavailable
	}
	view, _, err := present(ctx, readings.Set, readings.Root, grant, selected)
	if err != nil {
		return View{}, "", err
	}
	if selected != "" && view.Page == nil {
		return View{}, "", ErrChanged
	}
	view.Missing = readings.Missing
	var scope string
	for i, m := range readings.Marks {
		n := &view.Notes[i]
		n.Previous, n.Protection, n.Issue = m.Previous, m.Protection, m.Issue
		if m.Scope != "" && n.Properties.fromHeading {
			// 不对人工属性或回退的文件名解码。还原后也不允许空白标题。
			if title := archive.ReadingTitle(n.Properties.Title); simpleText(title) {
				n.Properties.Title = title
			}
		}
		if n.ID == selected {
			scope = m.Scope
		}
	}
	if err := view.resolveLinks(ctx, readings.Set, nil); err != nil {
		return View{}, "", err
	}
	if err := view.checkOrigin(ctx, readings.Set, nil, via); err != nil {
		return View{}, "", err
	}
	if err := ctx.Err(); err != nil {
		return View{}, "", err
	}
	return view, scope, nil
}
