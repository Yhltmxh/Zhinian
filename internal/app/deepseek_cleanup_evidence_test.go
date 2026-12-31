package app

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 双槽之外的文件已遭编辑或新增硬链接。保留现场并报告清理受阻，仍按发送意图核账。
func TestIsolatedSealedDamage(t *testing.T) {
	for _, step := range []string{policy.Ask, policy.Understand, trialWordStep} {
		for _, change := range []string{"edit", "link"} {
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
