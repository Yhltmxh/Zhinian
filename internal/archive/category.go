package archive

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// Category 只表示本地手动归类，空值恢复按来源项目圈选。
type Category struct {
	// Project 是本机集合内手动指定的项目，不能覆盖来源项目。
	Project string `json:"project"`
	// Domain 是用户指定的跨来源领域，不能从标题猜测。
	Domain string `json:"domain"`
}

// Grouped 将同一份原文与此刻的本地归属分开交给选样流程，不持久化候选。
type Grouped struct {
	// Ref 对应本次已核实的版本。
	Ref Ref
	// Input 是不可被分类改写的原始证据。
	Input Input
	// Category 供用户核对或撤去原分类。
	Category Category
	// Group 仅含用于筛选和规则匹配的身份。
	Group policy.Group
}

type classification struct {
	// Schema 只认可以完整重放的本地分类格式。
	Schema int `json:"schema"`
	// Conversation 禁止把一条会话的分类错挂到另一条。
	Conversation string `json:"conversation"`
	// Category 属于本机用户，和来源提供的项目字段互不覆盖。
	Category Category `json:"category"`
}

func (c Category) valid() bool {
	for _, s := range []string{c.Project, c.Domain} {
		if !utf8.ValidString(s) || utf8.RuneCountInString(s) > 128 || s != strings.TrimSpace(s) {
			return false
		}
		// 手动标签用于匹配拒绝规则。不可见的格式字符不能制造看似相同的第二个标签。
		visible := s == ""
		for _, r := range s {
			// 空盲文符号属于可打印字符，但没有可见点。
			if r == '\u2800' || !unicode.IsPrint(r) || unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) {
				return false
			}
			if r != ' ' && !unicode.IsMark(r) {
				visible = true
			}
		}
		if !visible {
			return false
		}
	}
	return true
}

// 不能用空分类代替丢失的记录，否则可能误放行被项目或领域限制的版本。
func (a *Archive) category(ctx context.Context, ref Ref, s policy.Status) (classification, error) {
	digest := s.CategoryDigest(ref.ID)
	if digest == "" {
		return classification{}, nil
	}
	release, err := a.acquire(ctx, policy.Access{Action: policy.Read, Source: ref.Source, Collection: ref.Collection, Record: ref.Scope()})
	if err != nil {
		return classification{}, err
	}
	defer release()
	r, err := a.data.ReadSnapshot("archive", "M"+digest)
	var c classification
	if err != nil || r.Revision != 1 || fingerprint(r.Body) != digest || json.Unmarshal(r.Body, &c, json.RejectUnknownMembers(true)) != nil || c.Schema != 1 || c.Conversation != ref.ID || !c.Category.valid() || c.Category == (Category{}) {
		return classification{}, ErrUnverified
	}
	return c, nil
}

// Grouped 核对指定修订的阅读许可和当前有效手动分类，再交付原文。
func (a *Archive) Grouped(ctx context.Context, ref Ref, head policy.Head) (Grouped, error) {
	e, err := a.readable(ctx, ref)
	if err != nil {
		return Grouped{}, err
	}
	s, err := a.policy.Status()
	if err != nil {
		return Grouped{}, err
	}
	if s.Head != head {
		return Grouped{}, policy.ErrConflict
	}
	c, err := a.category(ctx, ref, s)
	if err != nil {
		return Grouped{}, err
	}
	g := policy.Group{Source: ref.Source, Collection: ref.Collection, Conversation: ref.ID}
	namespace := ref.Source + "\x00" + ref.Collection + "\x00"
	if e.Input.ProjectKey != "" {
		g.Project = fingerprint([]byte("project\x00" + namespace + e.Input.ProjectKey))
	}
	if c.Category.Project != "" {
		g.Manual = fingerprint([]byte("manual\x00" + namespace + c.Category.Project))
	}
	if c.Category.Domain != "" {
		g.Domain = fingerprint([]byte("domain\x00" + c.Category.Domain))
	}
	if current, err := a.policy.Head(); err != nil {
		return Grouped{}, err
	} else if current != head {
		return Grouped{}, policy.ErrConflict
	}
	return Grouped{Ref: ref, Input: e.Input, Category: c.Category, Group: g}, nil
}

// Classify 用户一次明确设置或撤掉本地项目及领域，不写 Markdown 或原始版本。
func (a *Archive) Classify(ctx context.Context, ref Ref, head policy.Head, key string, c Category) (policy.Receipt, error) {
	if !c.valid() {
		return policy.Receipt{}, ErrInvalid
	}
	if _, err := a.readable(ctx, ref); err != nil {
		return policy.Receipt{}, err
	}
	assignment := policy.Assignment{Conversation: ref.ID}
	var body []byte
	if c != (Category{}) {
		var err error
		body, err = json.Marshal(classification{Schema: 1, Conversation: ref.ID, Category: c})
		if err != nil {
			return policy.Receipt{}, ErrInvalid
		}
		assignment.Digest = fingerprint(body)
	}
	cmd := policy.LocalCommand{RequestKey: key, ExpectedIdentity: head.Identity, ExpectedRevision: head.Revision, Action: policy.Classify, Source: ref.Source, Collection: ref.Collection, Records: []string{ref.Scope()}, Assignment: &assignment}
	if body != nil {
		release, err := a.policy.BeginClassification(ctx, cmd)
		if err != nil {
			return policy.Receipt{}, err
		}
		if release != nil {
			err = a.saveCategory("M"+assignment.Digest, body)
			release()
			if err != nil {
				return policy.Receipt{}, err
			}
		}
	}
	// 只有决定落盘后才让新分类可见。中断未生效的同内容记录可安全复用。
	receipt, _, err := a.policy.Decide(ctx, cmd)
	return receipt, err
}

func (a *Archive) saveCategory(id string, body []byte) error {
	record, err := a.data.ReadSnapshot("archive", id)
	if errors.Is(err, os.ErrNotExist) {
		if _, err := a.data.SaveSnapshot("archive", id, 0, body); err != nil {
			return ErrUnverified
		}
		return nil
	}
	if err != nil || record.Revision != 1 || !bytes.Equal(record.Body, body) {
		return ErrUnverified
	}
	return nil
}
