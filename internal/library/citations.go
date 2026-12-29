package library

import (
	"context"
	"regexp"
	"strconv"

	"github.com/Yhltmxh/Zhinian/internal/archive"
	"github.com/Yhltmxh/Zhinian/internal/local"
)

// 只接受独立一行的完整标识。会话标题、缩写、相邻文字和相似路径都不能选定归档原话。
var citationLine = regexp.MustCompile(`^依据 (C[0-9a-f]{64})@V([0-9a-f]{64})/M([1-9][0-9]{0,3})@([0-9a-f]{64})[ \t]*$`)

// Citations 从本次所选正文提取有序定位线索。返回的布尔值表示还有未列出的引用。
// 这里只读取笔记自身的文字，不据此访问任何资料或判定可读性。
func (p *Page) Citations(ctx context.Context) ([]archive.Citation, bool, error) {
	_, body, _ := local.SplitMarkdownHeader(p.Text)
	var result []archive.Citation
	for line := range prose(body, 0) {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		parts := citationLine.FindStringSubmatch(line)
		if parts == nil {
			continue
		}
		position, err := strconv.Atoi(parts[3])
		if err != nil || position > archive.MaxMessages {
			continue
		}
		if len(result) == MaxLinks {
			return result, true, nil
		}
		result = append(result, archive.Citation{Conversation: parts[1], Version: parts[2], Position: position, Mark: parts[4]})
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	return result, false, nil
}
