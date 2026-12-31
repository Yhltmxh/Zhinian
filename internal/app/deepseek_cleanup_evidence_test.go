package app

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 双槽之外的文件已遭编辑或新增硬链接。保留现场并报告清理受阻，仍按发送意图核账。
func TestIsolatedSealedDamage(t *testing.T) {
	for _, step := range []string{policy.Ask, policy.Understand, trialWordStep} {
		for _, change := range []string{"edit", "link", "oversized"} {
			t.Run(step+"/"+change, func(t *testing.T) {
				root := forceIsolatedStop(t, step, "sealed")
				ctx, data := t.Context(), filepath.Join(root, "data")
				s := &trialReplies{}
				a, wire := isolatedApp(t, openExportApp(t, data, filepath.Join(root, "output")).data, s)
				defer closeApp(t, a)
				defer a.Stop()
				ids, err := a.data.SnapshotIDs("attempts")
				if err != nil || len(ids) != 1 {
					t.Fatal("缺少原尝试", err)
				}
				dir := filepath.Join(data, "private", "attempts", ids[0])
				entries, err := os.ReadDir(dir)
				if err != nil {
					t.Fatal(err)
				}
				var path string
				for _, entry := range entries {
					if strings.HasPrefix(entry.Name(), ".writing-response-") {
						path = filepath.Join(dir, entry.Name())
					}
				}
				raw, err := os.ReadFile(path)
				if err != nil || !bytes.Contains(raw, []byte(`"response":`)) {
					t.Fatal("未在发布前停机")
				}
				preserved := raw
				alias := filepath.Join(root, "alias")
				if change == "link" {
					err = os.Link(path, alias)
				} else {
					preserved = append(bytes.Clone(raw), ' ')
					if change == "oversized" {
						preserved = append(preserved, make([]byte, local.SnapshotLimit+1025-len(preserved))...)
					}
					err = os.WriteFile(path, preserved, 0600)
				}
				if err != nil {
					t.Fatal(err)
				}
				for range 2 {
					if err = a.runChats(ctx); err != nil {
						t.Fatal("异动的临时件阻断会话核账", err)
					}
					if err = a.runModels(ctx); err != nil {
						t.Fatal("异动的临时件阻断词条核账", err)
					}
					if a.checkResponses(ctx) <= 0 {
						t.Fatal("未安排后续核对")
					}
					checkCleanupWarning(t, a, true)
					report, e := model.UsageReport(ctx, a.data)
					if e != nil || len(report.Tasks) != 1 || report.Tasks[0].State != "unknown" || report.All.Uncertain != 1 || report.All.Total.Missing != 1 {
						t.Fatal("没有按已提交发送意图结算", e)
					}
					if got, e := os.ReadFile(path); e != nil || !bytes.Equal(got, preserved) {
						t.Fatal("临时件被删除或改写")
					}
				}
				if change == "link" {
					err = os.Remove(alias)
				} else {
					err = os.WriteFile(path, raw, 0600)
				}
				if err != nil {
					t.Fatal(err)
				}
				if a.checkResponses(ctx) != 0 {
					t.Fatal("确认已清后仍不能结束核对")
				}
				checkCleanupWarning(t, a, false)
				checkCleared(t, data)
				s.check(t, wire, 0)
			})
		}
	}
}

func checkCleanupWarning(t *testing.T, a *App, want bool) {
	t.Helper()
	jobs, err := a.ListChatJobs(t.Context())
	if err != nil || jobs.Gap || jobs.Overall.Count != 1 || a.ConfirmDelivery(t.Context(), jobs) != nil {
		t.Fatal("三种用途的用量无法核实", err)
	}
	data, err := json.Marshal(jobs)
	if err != nil || bytes.Contains(data, []byte(`"cleanupPending":true`)) != want {
		t.Fatal("清理异常提示与实际现场不符", err)
	}
	ensureOmitted(t, jobs, ".writing-response-", "RAW_TRIAL", "NEVER_KEEP_TRACE", "PostgreSQL", "合成编号")
}

// 交接前后各强停一次，暂时移开业务证据或在同级留下异常目录。
// 先切到普通实例撤销暂存，双槽必须清空。还原现场后再由隔离实例判断是否已正式保存。
func TestIsolatedCleanupWithMissingEvidence(t *testing.T) {
	for _, step := range []string{policy.Ask, policy.Understand, trialWordStep} {
		areas := []string{"task", "unrelated", "sibling"}
		if step != trialWordStep {
			areas = append(areas, "chat")
		}
		for _, area := range areas {
			for _, cut := range []string{"received", "saved"} {
				t.Run(step+"/"+area+"/"+cut, func(t *testing.T) {
					root := forceIsolatedStop(t, step, cut)
					data := filepath.Join(root, "data")
					expireWithGap(t, data, root, step, area, cut)
					if cut == "saved" {
						for i := range 2 {
							resumeIsolatedChild(t, root, step, "cleared", i)
						}
					} else {
						checkLostBeforeStore(t, root, step)
					}
				})
			}
		}
	}
}

func expireWithGap(t *testing.T, data, root, step, area, cut string) {
	t.Helper()
	a := openApp(t, data)
	defer closeApp(t, a)
	ctx := t.Context()
	refs, err := model.PendingResponses(ctx, a.data)
	if err != nil || len(refs) != 1 || refs[0].Step != step {
		t.Fatal("未找到唯一原尝试", err)
	}
	ref := refs[0]
	ids, err := a.data.SnapshotIDs("attempts")
	if err != nil || len(ids) != 1 {
		t.Fatal("缺少原尝试目录", err)
	}
	private := filepath.Join(data, "private")
	parked := filepath.Join(root, "unavailable")
	junk := area == "unrelated" || area == "sibling"
	var path string
	if junk {
		name := strings.Repeat("2", 64)
		if area == "sibling" {
			name = ids[0]
		}
		path = filepath.Join(private, "attempts", name+".old")
		err = os.Mkdir(path, 0700)
	} else {
		if area == "task" {
			area = "chat-jobs"
			if step == trialWordStep {
				area = "model-jobs"
			}
		}
		path = filepath.Join(private, area, ref.Job)
		err = os.Rename(path, parked)
	}
	if err != nil {
		t.Fatal(err)
	}
	if junk {
		if _, err := model.UsageReport(ctx, a.data); err == nil {
			t.Fatal("异常入口被核账跳过")
		}
	}
	checkPresence := func(want bool) {
		s, e := a.data.ReadSnapshot("attempts", ids[0])
		if e != nil || bytes.Contains(s.Body, []byte(`"response":`)) != want {
			t.Fatal("未按暂存权保护原回答", e)
		}
	}
	checkPresence(true)
	if a.checkResponses(ctx) <= 0 {
		t.Fatal("缺口未安排复核")
	}
	// 只有无关异物时原任务和正式结果都可核实，已保存就须立即清理，无须等到撤权。
	checkPresence(area != "unrelated" || cut != "saved")
	revokeIME(t, a, policy.ResponseGrant(ref.Approval))
	a.checkResponses(ctx)
	checkPresence(false)
	checkCleared(t, data)
	if junk {
		if _, err = model.UsageReport(ctx, a.data); err == nil {
			t.Fatal("清理擅自放宽了损坏项核账")
		}
		err = os.Rename(path, parked)
	} else {
		err = os.Rename(parked, path)
	}
	if err != nil {
		t.Fatal("未保留原件", err)
	}
}

func checkLostBeforeStore(t *testing.T, root, step string) {
	t.Helper()
	data := filepath.Join(root, "data")
	s := &trialReplies{}
	a, wire := isolatedApp(t, openExportApp(t, data, filepath.Join(root, "output")).data, s)
	defer closeApp(t, a)
	defer a.Stop()
	if step == trialWordStep {
		if _, err := a.data.OpenVault(filepath.Join(root, "vault")); err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	for range 2 {
		if err := a.runChats(ctx); err != nil {
			t.Fatal(err)
		}
		if err := a.runModels(ctx); err != nil {
			t.Fatal(err)
		}
		report, e := model.UsageReport(ctx, a.data)
		if e != nil || len(report.Tasks) != 1 || report.All.Total.Known != "150" {
			t.Fatal("原尝试用量未保留", e)
		}
		row := report.Tasks[0]
		if step == trialWordStep {
			if row.State != "invalid" || row.Reason != "stage" {
				t.Fatal("未保存的建议被错误复用")
			}
			if ids, err := a.data.SnapshotIDs("results"); err != nil || len(ids) > 0 {
				t.Fatal("越权发布建议")
			}
		} else {
			if row.State != "received" || row.Reason != "unavailable" {
				t.Fatal("会话缺少重复请求风险依据")
			}
			if snap, err := a.data.ReadSnapshot("chat", row.Job); err != nil || snap.Revision != 1 {
				t.Fatal("越权发布回答")
			}
		}
		checkCleared(t, data)
		s.check(t, wire, 0)
	}
}

// 将普通实例重开在截止前 3 秒，不能因为原任务暂时缺失而退到 20 秒后的例行复查。
func TestIsolatedCleanupAtMissingTaskDeadline(t *testing.T) {
	f := trialNoteCase(t, trialObject)
	j, c := f.receive(t)
	r, err := f.a.readModel(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.a.Stop()
	path := filepath.Join(f.data, "private", "model-jobs", j.ID)
	parked := filepath.Join(f.data, "unavailable")
	if err = os.Rename(path, parked); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		end := time.Unix(c.Ticket.Expires, 0)
		time.Sleep(time.Until(end.Add(-3 * time.Second)))
		b := New(f.a.data)
		defer runWorker(t, b)()
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if before, e := model.Lookup(b.data, j.ID, j.Approval, r.Result); e != nil || !before.Staged {
			t.Fatal("失联使仍在期限内的暂存丢失", e)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		checkCleared(t, f.data)
		if now, e := model.Lookup(b.data, j.ID, j.Approval, r.Result); e != nil || now.State != "received" || now.Staged {
			t.Fatal("未在原截止时间撤下正文", e)
		}
	})
	if err = os.Rename(parked, path); err != nil {
		t.Fatal(err)
	}
	b, err := NewIsolated(f.a.data, f.wire)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Stop()
	if err = b.runModels(t.Context()); err != nil {
		t.Fatal(err)
	}
	panel := jobsPanel(t, b)
	if len(panel.Jobs) != 1 || panel.Jobs[0].State != "invalid" || panel.Usage.Tasks[0].Reason != "stage" {
		t.Fatal("失权的未保存建议被错误复用")
	}
	f.replies.check(t, f.wire, 1)
}

// 任何其他实例的空许可清单都不能用来证明本次尝试已失权。
func TestIsolatedCleanupMustUseOriginalPolicy(t *testing.T) {
	f := trialNoteCase(t, trialObject)
	job, _ := f.receive(t)
	d := f.a.data
	refs, err := model.PendingResponses(t.Context(), d)
	if err != nil || len(refs) != 1 || refs[0].Job != job.ID {
		t.Fatal("没有唯一暂存", err)
	}
	other := openApp(t, t.TempDir())
	defer closeApp(t, other)
	if err = refs[0].WithdrawExpired(d, other.policy); err == nil {
		t.Fatal("错用其他实例许可清单清除有效暂存")
	}
	if err = refs[0].WithdrawExpired(d, f.a.policy); err == nil {
		t.Fatal("提前清除本实例有效暂存")
	}
	f.pending(t, job)
	f.replies.check(t, f.wire, 1)
}
