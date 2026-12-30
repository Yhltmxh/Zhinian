package archive

import (
	"context"
	"errors"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func projectFingerprint(ref Ref, key string) string {
	if key == "" {
		return ""
	}
	return fingerprint([]byte("project\x00" + ref.Source + "\x00" + ref.Collection + "\x00" + key))
}

// ProjectHistory 为本次选样核对同一会话的其他来源项目，禁止从一版撤权推断另一版不受限。
// refs 来自签收清单，含不可读版本。不可读、缺签收或记录损坏一律按项目未知处理。
func (a *Archive) ProjectHistory(ctx context.Context, s policy.Status, refs []Ref) (policy.Status, error) {
	versions := make(map[string][]Ref)
	for _, ref := range refs {
		if ref.Scope() == "" {
			return policy.Status{}, ErrInvalid
		}
		versions[ref.ID] = append(versions[ref.ID], ref)
	}
	var groups []policy.Group
	for _, all := range versions {
		if err := ctx.Err(); err != nil {
			return policy.Status{}, err
		}
		var readable Ref
		for _, r := range all {
			if s.ReadGrant(r.Source, r.Collection, r.Scope()) != "" {
				readable = r
				break
			}
		}
		if readable.ID == "" {
			continue
		}
		unknown := policy.Group{Source: readable.Source, Collection: readable.Collection, Conversation: readable.ID}
		// 只数私有槽位，不借读权打开其他版本。防止损坏的任务被隔离后漏掉受限项目。
		release, err := a.acquire(ctx, policy.Access{Action: policy.Read, Source: readable.Source, Collection: readable.Collection, Record: readable.Scope()})
		if err != nil {
			return policy.Status{}, err
		}
		slots, err := a.versionSlots(readable)
		release()
		if err != nil || len(slots)+1 != len(all) {
			groups = append(groups, unknown)
		}
		if len(all) == 1 {
			continue
		}
		for _, r := range all {
			if s.ReadGrant(r.Source, r.Collection, r.Scope()) == "" {
				groups = append(groups, unknown)
				continue
			}
			e, err := a.readable(ctx, r)
			if errors.Is(err, ErrUnverified) || errors.Is(err, ErrPending) {
				groups = append(groups, unknown)
				continue
			}
			if err != nil {
				return policy.Status{}, err
			}
			g := unknown
			g.Project = projectFingerprint(r, e.Input.ProjectKey)
			groups = append(groups, g)
		}
	}
	if h, err := a.policy.Head(); err != nil {
		return policy.Status{}, err
	} else if h != s.Head {
		return policy.Status{}, policy.ErrConflict
	}
	return s.WithProjectHistory(groups), nil
}
