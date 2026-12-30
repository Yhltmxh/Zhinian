package app

import (
	"context"

	"github.com/Yhltmxh/Zhinian/internal/archive"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// CiteCommand 只允许从已选主库版本内按顺序选一条依据。
type CiteCommand struct {
	// Number 是本页已识别引用中的序号，从 1 开始。
	Number int `json:"number"`
	// Grant 是展示该条引用时对原话版本有效的阅读许可。
	Grant string `json:"grant"`
}

// CitationLink 将笔记自己的文字与当前可核实的归档证据分开。
type CitationLink struct {
	// Citation 仅来自本次已获准的主库正文。
	archive.Citation
	// Grant 只为有对应原话阅读决定的项提供查询入口。
	Grant string `json:"grant,omitzero"`
	// Quote 仅在主动定位并核实序号、版本与挂载后返回。
	Quote *archive.Quote `json:"quote,omitzero"`
	// OriginalID 只随核实后的引文返回，可另行打开原版会话。
	OriginalID string `json:"originalId,omitzero"`
}

// lookupCitations 只认本次扫描重读的原文。笔记里的标识不能直接作为归档查询参数。
// 未接库、失联、未获读权和版本不符都只保留原线索，不借此透露私有归档是否存在。
func (a *App) lookupCitations(ctx context.Context, status policy.Status, out *DirectoryView, want *CiteCommand) error {
	refs, limited, err := out.Page.Citations(ctx)
	if err != nil {
		return err
	}
	if want != nil && want.Number > len(refs) {
		return ErrInvalid
	}
	if len(refs) == 0 {
		return nil
	}
	out.CitationsLimited = limited
	out.Citations = make([]CitationLink, len(refs))
	for i, c := range refs {
		out.Citations[i].Citation = c
	}
	_, root := a.location("sources", status.Head.Identity)
	if root == "" {
		return nil
	}
	index, _, err := a.archiveIndex(ctx)
	if err != nil {
		// 私有归档暂不可用时保留主库原文，所有引用均不给查询入口。
		return ctx.Err()
	}
	for i := range out.Citations {
		link := &out.Citations[i]
		scope := link.Scope()
		id := catalogID(status.Head.Identity, scope)
		e, ok := index[id]
		if !ok || e.root != root || e.ref.Scope() != scope {
			continue
		}
		grant := status.ReadGrant(e.ref.Source, e.ref.Collection, scope)
		if grant == "" {
			continue
		}
		out.sourceRoot = root
		link.Grant = grant
		if want == nil || want.Number != i+1 {
			continue
		}
		if grant != want.Grant {
			return ErrConflict
		}
		q, err := a.archive.Cite(ctx, e.ref, link.Citation)
		if err != nil {
			link.Grant = ""
			continue
		}
		link.Quote, link.OriginalID = &q, id
	}
	return ctx.Err()
}

func (a *App) sameSource(v DirectoryView) bool {
	if v.sourceRoot == "" {
		return true
	}
	_, root := a.location("sources", v.head.Identity)
	return root == v.sourceRoot
}
