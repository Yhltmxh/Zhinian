package app

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 在准备复制后中断。重启只有签收记录，无法判断目标现场，必须等待人工核对。
func interruptedReview(t *testing.T, data, vault, target string) BackupJob {
	t.Helper()
	a := openBackupApp(t, data, vault, target)
	defer closeApp(t, a)
	defer a.Stop()
	j := backupOnce(t, a, chooseBackup(t, a, "1", "2"))
	r, _, err := a.readBackup(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	r.State, r.Cutoff = "preparing", time.Now().UTC()
	j, err = a.saveBackup(r, j.Revision)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func reviewDecision(t *testing.T, a *App, j BackupJob) ReviewBackupCommand {
	t.Helper()
	return ReviewBackupCommand{Decision: decide(t, a, "3"), ID: j.ID, Report: j.Report, Confirm: true}
}

func TestReviewBackupRetainsFailureAcrossRestart(t *testing.T) {
	data, vault, target := t.TempDir(), t.TempDir(), t.TempDir()
	j := interruptedReview(t, data, vault, target)
	// 同名原件只作为证据，确认不得改动或删除。
	dir := filepath.Join(target, "ZhinianBackups")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	files := []string{"." + j.ID + ".part", j.ID + ".zip"}
	for _, name := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var c ReviewBackupCommand
	var original BackupJob
	for i := range 3 {
		func() {
			a := openBackupApp(t, data, vault, target)
			defer closeApp(t, a)
			defer a.Stop()
			if err := a.recoverBackups(t.Context()); err != nil {
				t.Fatal(err)
			}
			before := panelForTest(t, a)
			if len(before.Jobs) != 1 {
				t.Fatal("签收缺失或重复")
			}
			if i == 0 {
				original = before.Jobs[0]
				if !original.Review || original.Reviewed || original.State != "failed" || !digestID.MatchString(original.Report) ||
					original.Revision != j.Revision+1 || len(currentMessages(t, a).Todos) != 1 {
					t.Fatal("中断后没有需核对的唯一失败回执")
				}
				c = reviewDecision(t, a, original)
			}
			if err := a.ReviewBackup(t.Context(), c); err != nil {
				t.Fatal("无法确认或按原决定核对人工记录", err)
			}
			after := panelForTest(t, a)
			if before.Head != after.Head || len(after.Jobs) != 1 || !after.Jobs[0].Reviewed {
				t.Fatal("确认改变了授权、签收数量或没有保留")
			}
			got := after.Jobs[0]
			got.Reviewed = false
			if got != original {
				t.Fatal("人工确认改写了原执行状态或失败原因")
			}
			m := currentMessages(t, a)
			if len(m.Todos) != 0 || len(m.Updates) != 1 || m.Updates[0] != (MessageRef{j.ID, "backup", "failed", original.Updated}) {
				t.Fatal("人工核对后应保留未完成消息，不可继续提醒或当作已校验")
			}
			if s, err := a.data.ReadSnapshot("backupreviews", j.ID); err != nil || s.Revision != 1 {
				t.Fatal("重复提交产生了额外记录")
			}
			changed := c
			changed.RequestKey = secondKey
			if err := a.ReviewBackup(t.Context(), changed); !errors.Is(err, ErrConflict) {
				t.Fatal("另一页覆盖了已有确认")
			}
			for _, name := range files {
				if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != name {
					t.Fatal("原目标被改动")
				}
			}
		}()
	}
}

func TestReviewBackupRejectsStaleAndUnconfirmed(t *testing.T) {
	data, vault, target := t.TempDir(), t.TempDir(), t.TempDir()
	j := interruptedReview(t, data, vault, target)
	a := openBackupApp(t, data, vault, target)
	defer closeApp(t, a)
	defer a.Stop()
	c := reviewDecision(t, a, j)
	c.Report = strings.Repeat("1", 64)
	if err := a.ReviewBackup(t.Context(), c); !errors.Is(err, ErrConflict) {
		t.Fatal("运行中接受了人工确认", err)
	}
	if err := a.recoverBackups(t.Context()); err != nil {
		t.Fatal(err)
	}
	c = reviewDecision(t, a, panelForTest(t, a).Jobs[0])
	for _, change := range []func(*ReviewBackupCommand){
		func(x *ReviewBackupCommand) { x.Confirm = false },
		func(x *ReviewBackupCommand) { x.ID = "../backup" },
		func(x *ReviewBackupCommand) { x.ID = "B" + strings.Repeat("0", 64) },
		func(x *ReviewBackupCommand) { x.Report = "" },
		func(x *ReviewBackupCommand) { x.Report = strings.Repeat("f", 64) },
		func(x *ReviewBackupCommand) { x.RequestKey = "" },
		func(x *ReviewBackupCommand) { x.ExpectedRevision++ },
		func(x *ReviewBackupCommand) { x.ExpectedIdentity = strings.Repeat("e", 64) },
	} {
		invalid := c
		change(&invalid)
		if err := a.ReviewBackup(t.Context(), invalid); err == nil {
			t.Fatal("接受了缺确认、目标或修订不一致的决定")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := a.ReviewBackup(ctx, c); !errors.Is(err, context.Canceled) {
		t.Fatal("请求已取消仍提交确认", err)
	}
	if _, err := a.Revoke(t.Context(), RevokeCommand{Decision: decide(t, a, "4"), Grant: panelForTest(t, a).Vault.Grant}); err != nil {
		t.Fatal(err)
	}
	if err := a.ReviewBackup(t.Context(), c); !errors.Is(err, ErrConflict) {
		t.Fatal("撤权后旧页面仍能确认")
	}
	c.Decision = decide(t, a, "5")
	if m := currentMessages(t, a); len(m.Todos) != 1 || len(m.Updates) != 0 {
		t.Fatal("旧决定撤下了待办")
	}
	a.holdBackups()
	if err := a.ReviewBackup(t.Context(), c); !errors.Is(err, ErrStorage) {
		t.Fatal("停用备份后仍能确认")
	}
	a.Stop()
	if err := a.ReviewBackup(t.Context(), c); !errors.Is(err, ErrStopped) {
		t.Fatal("停服后仍能确认")
	}
	if _, err := os.Stat(filepath.Join(data, "private", "backupreviews", j.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("拒绝后留下了人工决定")
	}
}

func TestReviewBackupKeepsTodoWhenDecisionDamaged(t *testing.T) {
	data, vault, target := t.TempDir(), t.TempDir(), t.TempDir()
	j := interruptedReview(t, data, vault, target)
	a := openBackupApp(t, data, vault, target)
	defer closeApp(t, a)
	defer a.Stop()
	if err := a.recoverBackups(t.Context()); err != nil {
		t.Fatal(err)
	}
	c := reviewDecision(t, a, panelForTest(t, a).Jobs[0])
	if err := a.ReviewBackup(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(data, "private", "backupreviews", j.ID, "1.json")
	if err := os.WriteFile(path, []byte("损坏"), 0600); err != nil {
		t.Fatal(err)
	}
	got := panelForTest(t, a).Jobs[0]
	if got.Reviewed || !got.Review || got.Report != "" || len(currentMessages(t, a).Todos) != 1 {
		t.Fatal("损坏的确认隐藏了待办或仍允许操作")
	}
	if err := a.ReviewBackup(t.Context(), c); !errors.Is(err, ErrStorage) {
		t.Fatal("覆盖损坏的确认", err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "损坏" {
		t.Fatal("改写损坏记录")
	}
}

// 外层两代和摘要正常也不能信任缺字段或串到另一策略的决定。
func TestReviewBackupChecksStoredDecision(t *testing.T) {
	for _, issue := range []string{"missing", "null", "older", "future", "foreign", "later"} {
		t.Run(issue, func(t *testing.T) {
			data, vault, target := t.TempDir(), t.TempDir(), t.TempDir()
			j := interruptedReview(t, data, vault, target)
			a := openBackupApp(t, data, vault, target)
			defer closeApp(t, a)
			defer a.Stop()
			if err := a.recoverBackups(t.Context()); err != nil {
				t.Fatal(err)
			}
			p := panelForTest(t, a)
			c := reviewDecision(t, a, p.Jobs[0])
			raw, err := json.Marshal(c)
			var fields map[string]any
			if err != nil || json.Unmarshal(raw, &fields) != nil {
				t.Fatal("无法构造决定")
			}
			switch issue {
			case "missing":
				delete(fields, "expectedRevision")
			case "null":
				fields["expectedRevision"] = nil
			case "older":
				fields["expectedRevision"] = c.ExpectedRevision - 1
			case "future":
				fields["expectedRevision"] = c.ExpectedRevision + 1
			case "foreign":
				fields["expectedIdentity"] = strings.Repeat("a", 64)
			case "later":
				if _, err := a.Revoke(t.Context(), RevokeCommand{Decision: decide(t, a, "4"), Grant: p.Vault.Grant}); err != nil {
					t.Fatal(err)
				}
			}
			body, err := json.Marshal(map[string]any{"schema": 1, "command": fields})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := a.data.SaveSnapshot("backupreviews", j.ID, 0, body); err != nil {
				t.Fatal(err)
			}
			got := panelForTest(t, a).Jobs[0]
			m := currentMessages(t, a)
			if issue == "later" {
				if !got.Reviewed || got.Report == "" || len(m.Todos) != 0 {
					t.Fatal("后来的其他许可变更误撤已确认的处理结果")
				}
				return
			}
			if got.Reviewed || got.Report != "" || len(m.Todos) != 1 {
				t.Fatal("不完整、超前或串号的决定隐藏了原待办")
			}
			if err := a.ReviewBackup(t.Context(), c); !errors.Is(err, ErrStorage) {
				t.Fatal("仍允许重写无效决定", err)
			}
		})
	}
}
