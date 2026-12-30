package app

import (
	"context"
	"encoding/json/v2"
	"errors"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/archive"
	"github.com/Yhltmxh/Zhinian/internal/distill"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func sampleQuery(t *testing.T, a *App) SampleQuery {
	t.Helper()
	d := decide(t, a, "1")
	return SampleQuery{ExpectedIdentity: d.ExpectedIdentity, ExpectedRevision: d.ExpectedRevision, Options: distill.Options{Mode: "recommend", Count: 5}}
}

func TestSampleDeliveryAfterProjectImport(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	ctx := t.Context()
	limited := sampleImport(t, a, strings.Replace(exported, "e1", "e2", 1), "123", 1)
	allowed := sampleImport(t, a, strings.Replace(exported, `"project_id":"p"`, `"project_id":"q"`, 1), "456", 1)
	if _, err := a.Restrict(ctx, RestrictCommand{Decision: decide(t, a, "7"), ID: limited, By: "project"}); err != nil {
		t.Fatal(err)
	}
	// 先签收新版本，再选样。后台随后完成同一会话的受限项目版，不会再改权限修订。
	p, err := a.InspectUpload(ctx, uploadTicket(t, a, "8", 1), strings.NewReader("["+exported+"]"))
	if err != nil || len(p.Options) != 1 {
		t.Fatal("重导预检失败", err)
	}
	j := admit(t, a, selectionCommand(t, a, p, "9", 0))
	q := sampleQuery(t, a)
	v, err := a.Samples(ctx, q)
	if err != nil || len(v.Items) != 1 || v.Items[0].ID != allowed {
		t.Fatal("只应选中原先的可读版本", err)
	}
	manual := q
	manual.Mode, manual.Selected, manual.Check = "manual", []distill.Pick{v.Items[0].Pick}, v.Digest
	checked, err := a.Samples(ctx, manual)
	if err != nil || !checked.Checked || a.ConfirmDelivery(ctx, checked) != nil {
		t.Fatal("签收后未运行时应可复核", err)
	}
	encoded, err := json.Marshal(checked)
	var copied SampleView
	if err != nil || json.Unmarshal(encoded, &copied) != nil || a.ConfirmDelivery(ctx, copied) == nil {
		t.Fatal("页面副本不能代替后台原始结果")
	}
	runOneJob(t, a, j)
	for _, old := range []SampleView{v, checked} {
		if err := a.ConfirmDelivery(ctx, old); !errors.Is(err, ErrConflict) {
			t.Error("仍交付已过时的选样", err)
		}
	}
	fresh, err := a.Samples(ctx, q)
	if err != nil || fresh.Head != v.Head || len(fresh.Items) != 0 || fresh.Locked != 1 || a.ConfirmDelivery(ctx, fresh) != nil {
		t.Fatal("同一权限下未按新版本重新筛选", err)
	}
	if _, err := a.Samples(ctx, manual); !errors.Is(err, ErrInvalid) {
		t.Fatal("仍可按原摘要选中受限会话", err)
	}
}

func TestLocalSampleNeedsCurrentReadAndExactDigest(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	ctx := t.Context()
	p := preview(t, a, "1")
	runOneJob(t, a, admit(t, a, selectionCommand(t, a, p, "2", 0, 1, 2)))
	q := sampleQuery(t, a)
	if s, err := a.Samples(ctx, q); err != nil || len(s.Rows) != 0 || s.Locked != 3 || s.Digest != "" {
		t.Fatal("选样越过阅读许可", err)
	}
	cat, err := a.Archives(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id := cat.Rows[0].ID
	change := CategoryCommand{Decision: decide(t, a, "3"), ID: id, Category: archive.Category{Project: "合成归档", Domain: "决策"}}
	if _, err := a.SetCategory(ctx, change); !errors.Is(err, ErrDenied) {
		t.Fatal("未获读权可手动分类", err)
	}
	if _, err := a.Restrict(ctx, RestrictCommand{Decision: change.Decision, ID: id, By: "source"}); !errors.Is(err, ErrDenied) {
		t.Fatal("未获读权可设规则", err)
	}
	read, err := a.AllowRead(ctx, ReadCommand{Decision: decide(t, a, "4"), Selected: []string{id, cat.Rows[2].ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Samples(ctx, q); !errors.Is(err, ErrConflict) {
		t.Fatal("重新授权后旧查询仍有效", err)
	}
	if _, err := a.SetCategory(ctx, change); !errors.Is(err, ErrConflict) {
		t.Fatal("错修订更新分类", err)
	}
	q = sampleQuery(t, a)
	s, err := a.Samples(ctx, q)
	if err != nil || len(s.Items) != 2 || s.Locked != 1 || len(s.Rows) != 2 || s.Checked || a.ConfirmDelivery(ctx, s) != nil {
		t.Fatal("本地候选错误", err)
	}
	if data, err := json.Marshal(s); err != nil || strings.Contains(string(data), p.Options[1].Title) || strings.Contains(string(data), "预算还没定") {
		t.Fatal("清单显示未授权标题或消息")
	}
	q.Mode = "manual"
	q.Check = s.Digest
	q.Selected = []distill.Pick{s.Items[1].Pick, s.Items[0].Pick}
	if v, err := a.Samples(ctx, q); err != nil || !v.Checked || v.Digest != s.Digest {
		t.Fatal("清单无法复核", err)
	}
	q.Selected[0].Level = 3
	if v, err := a.Samples(ctx, q); !errors.Is(err, ErrConflict) || v.Checked {
		t.Fatal("篡改目标后仍可核对", err)
	}
	q.Check = ""
	q.Selected = append(q.Selected, distill.Pick{ID: cat.Rows[1].ID, Level: 3})
	if _, err := a.Samples(ctx, q); !errors.Is(err, ErrInvalid) {
		t.Fatal("允许夹带未读项", err)
	}
	change.Decision = decide(t, a, "5")
	if _, err := a.SetCategory(ctx, change); err != nil {
		t.Fatal(err)
	}
	if a.ConfirmDelivery(ctx, s) == nil {
		t.Fatal("分类变化后泄露旧候选")
	}
	bad := change
	bad.Decision = decide(t, a, "6")
	bad.Project = " \t"
	if _, err := a.SetCategory(ctx, bad); !errors.Is(err, ErrInvalid) {
		t.Fatal("手动项目未校验", err)
	}
	q = sampleQuery(t, a)
	q.Priority = "决策"
	s, err = a.Samples(ctx, q)
	if err != nil || s.Rows[0].ID != id || s.Rows[0].Category != change.Category {
		t.Fatal("优先领域未反映手动分类", err)
	}
	if _, err := a.Revoke(ctx, RevokeCommand{Decision: decide(t, a, "6"), Grant: read.ID}); err != nil {
		t.Fatal(err)
	}
	if err := a.ConfirmDelivery(ctx, s); !errors.Is(err, ErrDenied) {
		t.Fatal("撤权后仍能交付旧清单")
	}
	if v, err := a.Samples(ctx, sampleQuery(t, a)); err != nil || v.Locked != 3 || len(v.Rows) != 0 {
		t.Fatal("撤权后继续读原文", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := a.Samples(cancelled, sampleQuery(t, a)); !errors.Is(err, context.Canceled) {
		t.Fatal("取消后仍构造清单", err)
	}
}

func sampleImport(t *testing.T, a *App, data string, keys string, number int) string {
	t.Helper()
	ticket := uploadTicket(t, a, keys[:1], number)
	ctx := t.Context()
	p, err := a.InspectUpload(ctx, ticket, strings.NewReader("["+data+"]"))
	if err != nil || len(p.Options) != 1 {
		t.Fatal("导出无效", err)
	}
	j := admit(t, a, selectionCommand(t, a, p, keys[1:2], 0))
	runOneJob(t, a, j)
	list, err := a.Archives(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list.Rows {
		if r.JobID == j.ID {
			if _, err := a.AllowRead(ctx, ReadCommand{Decision: decide(t, a, keys[2:]), Selected: []string{r.ID}}); err != nil {
				t.Fatal(err)
			}
			return r.ID
		}
	}
	t.Fatal("找不到新版本")
	return ""
}

func TestRestrictExistingAndFutureProjectAfterRestart(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := t.TempDir()
	ctx := t.Context()
	var only RestrictCommand
	var receipt policy.Receipt
	t.Run("从原文设限", func(t *testing.T) {
		a := openApp(t, dir)
		defer closeApp(t, a)
		defer a.Stop()
		id := sampleImport(t, a, exported, "123", 1)
		only = RestrictCommand{Decision: decide(t, a, "4"), ID: id, By: "project"}
		var err error
		if receipt, err = a.Restrict(ctx, only); err != nil {
			t.Fatal(err)
		}
		if r, err := a.Restrict(ctx, only); err != nil || r != receipt {
			t.Fatal("同键未返回原决定", err)
		}
		bad := only
		bad.By = "source"
		if _, err := a.Restrict(ctx, bad); !errors.Is(err, ErrConflict) {
			t.Fatal("同键扩大限制", err)
		}
		if _, err := a.Revoke(ctx, RevokeCommand{Decision: decide(t, a, "5"), Grant: receipt.ID}); !errors.Is(err, ErrDenied) {
			t.Fatal("普通撤销绕过设限", err)
		}
	})
	a := openApp(t, dir)
	defer closeApp(t, a)
	defer a.Stop()
	added := sampleImport(t, a, strings.Replace(exported, "e1", "e2", 1), "567", 1)
	other := sampleImport(t, a, exported, "89a", 2)
	if _, err := a.SetCategory(ctx, CategoryCommand{Decision: decide(t, a, "b"), ID: added, Category: archive.Category{Domain: "优先", Project: "不同"}}); err != nil {
		t.Fatal(err)
	}
	q := sampleQuery(t, a)
	q.Priority = "优先"
	v, err := a.Samples(ctx, q)
	if err != nil || len(v.Rows) != 3 || len(v.Rules) != 1 || v.Rules[0].Example == "" || v.Rules[0].Matches != 2 || v.Rules[0].ID != receipt.ID || len(v.Items) != 1 || v.Items[0].ID != other {
		t.Fatal("项目、同名或新会话越界", err)
	}
	q.Mode = "manual"
	q.Selected = []distill.Pick{{ID: added, Level: 3}}
	if _, err := a.Samples(ctx, q); !errors.Is(err, ErrInvalid) {
		t.Fatal("手选绕过只归档", err)
	}
	cmd := RemoveRuleCommand{Decision: decide(t, a, "c"), Grant: receipt.ID}
	if _, err := a.RemoveRule(ctx, cmd); err != nil {
		t.Fatal(err)
	}
	if _, err := a.RemoveRule(ctx, cmd); err != nil {
		t.Fatal("移除响应丢失无法重试", err)
	}
	if r, err := a.Restrict(ctx, only); err != nil || !r.Revoked || r.Revision != receipt.Revision {
		t.Fatal("旧决定复活", err)
	}
	q = sampleQuery(t, a)
	q.Mode = "manual"
	if v, err := a.Samples(ctx, q); err != nil || len(v.Items) != 0 || len(v.Rules) != 0 || len(v.Rows) != 3 {
		t.Fatal("移除后自行纳入批次", err)
	}
	q.Mode = "recommend"
	if v, err := a.Samples(ctx, q); err != nil || len(v.Items) != 3 {
		t.Fatal("未恢复资格", err)
	}
}

func TestBackupAndStopBlockCategoryDecisions(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	ctx := t.Context()
	id := sampleImport(t, a, exported, "123", 1)
	d := decide(t, a, "4")
	q := sampleQuery(t, a)
	for _, want := range []error{ErrBackingUp, ErrStopped} {
		if want == ErrBackingUp {
			a.backup = "test"
		} else {
			a.backup = ""
			a.Stop()
		}
		if _, err := a.Restrict(ctx, RestrictCommand{Decision: d, ID: id, By: "source"}); !errors.Is(err, want) {
			t.Fatal("规则写入未暂停", err)
		}
		if _, err := a.SetCategory(ctx, CategoryCommand{Decision: d, ID: id, Category: archive.Category{Domain: "合成"}}); !errors.Is(err, want) {
			t.Fatal("归属切换未暂停", err)
		}
		if _, err := a.RemoveRule(ctx, RemoveRuleCommand{Decision: d, Grant: "G" + strings.Repeat("a", 64)}); !errors.Is(err, want) {
			t.Fatal("移除操作未暂停", err)
		}
	}
	if _, err := a.Samples(ctx, q); !errors.Is(err, ErrStopped) {
		t.Fatal("停服后交付清单", err)
	}
}

func TestProjectRuleFollowsConversationAcrossChangedProject(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	for _, which := range []string{"first", "later"} {
		t.Run(which, func(t *testing.T) {
			a := openApp(t, t.TempDir())
			defer closeApp(t, a)
			defer a.Stop()
			ctx := t.Context()
			first := sampleImport(t, a, exported, "123", 1)
			next := sampleImport(t, a, strings.Replace(exported, `"project_id":"p"`, `"project_id":"p2"`, 1), "456", 1)
			limited, other := first, next
			if which == "later" {
				limited, other = next, first
			}
			limit, err := a.Restrict(ctx, RestrictCommand{Decision: decide(t, a, "7"), ID: limited, By: "project"})
			if err != nil {
				t.Fatal(err)
			}
			for _, revoke := range []bool{false, true} {
				if revoke {
					l, err := a.Archives(ctx)
					if err != nil {
						t.Fatal(err)
					}
					for _, r := range l.Rows {
						if r.ID == limited {
							if _, err := a.Revoke(ctx, RevokeCommand{Decision: decide(t, a, "8"), Grant: r.ReadGrant}); err != nil {
								t.Fatal(err)
							}
						}
					}
				}
				q := sampleQuery(t, a)
				q.Keyword = "甲的原话"
				s, err := a.Samples(ctx, q)
				if err != nil || len(s.Items) != 0 || len(s.Rules) != 1 || len(s.Rows) == 0 {
					t.Fatal("同会话转项目后进入推荐", err)
				}
				if revoke && (s.Rules[0].Matches != 0 || s.Rules[0].Example != "" || s.Locked != 1) {
					t.Fatal("泄漏被撤权版的分类")
				}
				for _, r := range s.Rows {
					if r.Hit || r.Characters != 0 || r.State != "only" && !revoke || r.State != "unknown" && revoke {
						t.Fatal("受限原话参与排序")
					}
				}
				q.Mode = "manual"
				q.Selected = []distill.Pick{{ID: other, Level: 3}}
				if _, err := a.Samples(ctx, q); !errors.Is(err, ErrInvalid) {
					t.Fatal("手选同会话其他版本绕过限制")
				}
			}
			if _, err := a.RemoveRule(ctx, RemoveRuleCommand{Decision: decide(t, a, "9"), Grant: limit.ID}); err != nil {
				t.Fatal(err)
			}
			if s, err := a.Samples(ctx, sampleQuery(t, a)); err != nil || len(s.Items) != 1 || s.Items[0].ID != other {
				t.Fatal("未按决定移除", err)
			}
		})
	}
}
