package model

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 固定样本与旧协议替身没有暂存发布许可。
func supplement(d *local.Data, c intent, usage []byte) error {
	return supplementReceipt(context.Background(), d, nil, policy.ModelPlan{}, c, usage)
}

func TestUsageReceipts(t *testing.T) {
	for _, v := range []struct {
		s    string
		want reading
	}{
		{`{"prompt_tokens":120,"completion_tokens":30,"prompt_tokens_details":{"cached_tokens":110},"cost":1}`, reading{120, 30, 150}},
		{`{"total_tokens":40}`, reading{-1, -1, 40}},
		{`{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}`, reading{0, 0, 0}},
		{`{}`, reading{-1, -1, -1}},
		{`null`, reading{-1, -1, -1}},
		{`{"prompt_tokens":-1,"completion_tokens":"2","total_tokens":1.5}`, reading{-1, -1, -1}},
		{`{"prompt_tokens":1,"completion_tokens":2,"total_tokens":null}`, reading{1, 2, -1}},
		{`{"total_tokens":18446744073709551616}`, reading{-1, -1, -1}},
		{`{"prompt_tokens":9223372036854775807,"completion_tokens":1}`, reading{math.MaxInt64, 1, -1}},
		{`{"total_tokens":1,"total_tokens":2}`, reading{-1, -1, -1}},
		{`{"prompt_tokens":120,"completion_tokens":30,"total_tokens":1}`, reading{-2, -2, -2}},
		{`{"text":"total_tokens = 500","provider_price":33}`, reading{-1, -1, -1}},
	} {
		if got := usageOf([]byte(v.s)).counts(); got != v.want {
			t.Errorf("读数 %v，预期 %v", got, v.want)
		}
	}
}

func pendingAttempt(t *testing.T, d *local.Data, c intent) attempt {
	t.Helper()
	a, fresh, err := prepare(t.Context(), d, c, fixtureGrant(c))
	if err != nil || !fresh {
		t.Fatal("未登记", err)
	}
	for _, state := range []string{sending, unknown} {
		a.State = state
		a, err = updateAttempt(d, a)
		if err != nil {
			t.Fatal(err)
		}
	}
	return a
}

func TestUsageRecovery(t *testing.T) {
	path := t.TempDir()
	var first, second attempt
	one := []byte(`{"prompt_tokens":120,"completion_tokens":30,"total_tokens":150,"cost":"NO-FEE-MARKER"}`)
	withModelData(t, path, func(d *local.Data) {
		c := firstIntent()
		first = pendingAttempt(t, d, c)
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				if err := supplement(d, first.Intent, one); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		s, err := d.ReadSnapshot("attempts", first.ID)
		if err != nil || s.Revision != 4 || bytes.Contains(s.Body, []byte("NO-FEE-MARKER")) || bytes.Contains(s.Body, []byte("cost")) {
			t.Fatal("重复统计或保存了金额", err)
		}
		c.Job = id("b")
		c.Approval = "G" + id("c")
		c.Evidence = []string{id("d")}
		c.Result = id("e")
		c.Model, c.Recipient, c.Scope = "offline-two", id("3"), id("1")
		second = pendingAttempt(t, d, c)
		c.Job = id("e")
		c.Approval = "G" + id("f")
		c.Evidence = []string{id("a")}
		c.Result = id("9")
		a, _, err := prepare(t.Context(), d, c, fixtureGrant(c))
		if err != nil {
			t.Fatal(err)
		}
		a.State = notSent
		if _, err := updateAttempt(d, a); err != nil {
			t.Fatal(err)
		}
		if err := supplement(d, c, one); err != ErrConflict {
			t.Fatal("给证实未发的尝试加用量", err)
		}
	})
	withModelData(t, path, func(d *local.Data) {
		report, err := UsageReport(t.Context(), d)
		if err != nil || !report.Simulation || len(report.Tasks) != 3 || len(report.Models) != 2 || report.All.Count != 2 || report.All.Uncertain != 2 || report.All.Total.Known != "150" || report.All.Total.Missing != 1 || report.All.Input.Known != "120" || report.All.Output.Known != "30" {
			t.Fatal("重启后总数错误", err)
		}
		late := []byte(`{"total_tokens":40}`)
		other := second.Intent
		other.Step = "other.step"
		if err := supplement(d, other, late); err != ErrConflict {
			t.Fatal("跨步骤补报用量", err)
		}
		bad := second.Intent
		bad.Approval = first.Intent.Approval
		if err := supplement(d, bad, late); err != ErrConflict {
			t.Fatal("接受错误归属", err)
		}
		for range 2 {
			if err := supplement(d, second.Intent, late); err != nil {
				t.Fatal(err)
			}
		}
		report, err = UsageReport(t.Context(), d)
		if err != nil || report.All.Total.Known != "190" || report.All.Total.Missing != 0 || report.All.Input.Missing != 1 || report.All.Output.Missing != 1 || report.Models[1].Totals.Total.Known != "40" {
			t.Fatal("迟到回执未分别核算", err)
		}
		raw, err := json.Marshal(report)
		if err != nil || strings.Contains(string(raw), "NO-FEE-MARKER") {
			t.Fatal("暴露平台字段")
		}
		for _, value := range []string{"41", "40"} {
			if err := supplement(d, second.Intent, []byte(`{"total_tokens":`+value+"}")); err != nil {
				t.Fatal(err)
			}
		}
		report, err = UsageReport(t.Context(), d)
		if err != nil || report.All.Total.Known != "150" || report.All.Total.Conflicts != 1 || report.All.Total.Missing != 1 || report.Models[1].Totals.Total.Known != "" {
			t.Fatal("冲突回执应持续待核对", err)
		}
		if _, _, err := prepare(t.Context(), d, second.Intent, fixtureGrant(second.Intent)); err != nil {
			t.Fatal(err)
		}
		if a, err := readAttempt(d, second.ID); err != nil || a.State != unknown {
			t.Fatal("用量改变送达状态", err)
		}
	})
}

func TestUsageOverflowAndNoConsumption(t *testing.T) {
	d := open(t, t.TempDir())
	if u, err := UsageReport(t.Context(), d); err != nil || u.All.Count != 0 || u.All.Total.Known != "" {
		t.Fatal("无记录时伪造了用量")
	}
	var c Count
	c.add(math.MaxInt64)
	c.add(1)
	c.add(0)
	if !c.Overflow || c.Known != "" {
		t.Fatal("汇总上溢未标明")
	}
	c = Count{}
	c.add(0)
	c.add(-1)
	if c.Known != "0" || c.Missing != 1 {
		t.Fatal("零与未知未分开")
	}
	a := pendingAttempt(t, d, firstIntent())
	if _, err := d.SaveSnapshot("attempts", a.ID, a.revision, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if _, err := UsageReport(t.Context(), d); !errors.Is(err, ErrStorage) {
		t.Fatal("漏报损坏项")
	}
}

func TestUsageOrderIndependence(t *testing.T) {
	parts := []string{`{"prompt_tokens":120}`, `{"total_tokens":100}`, `{"total_tokens":150}`}
	for _, order := range [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
		path := t.TempDir()
		c := firstIntent()
		withModelData(t, path, func(d *local.Data) {
			pendingAttempt(t, d, c)
			for _, i := range order {
				if err := supplement(d, c, []byte(parts[i])); err != nil {
					t.Fatal(err)
				}
			}
		})
		withModelData(t, path, func(d *local.Data) {
			if err := supplement(d, c, []byte(parts[order[1]])); err != nil {
				t.Fatal(err)
			}
			r, err := UsageReport(t.Context(), d)
			if err != nil || r.All.Input.Known != "120" || r.All.Input.Missing != 0 || r.All.Total.Conflicts != 1 || r.All.Total.Known != "" {
				t.Errorf("回执顺序 %v 影响了分项计数", order)
			}
		})
	}
}

func TestUsageSplitReceipts(t *testing.T) {
	for _, x := range []struct{ first, want string }{
		{`{"prompt_tokens":120}`, "150"},
		{`{"prompt_tokens":120,"total_tokens":null}`, ""},
		{`{"prompt_tokens":120,"total_tokens":-2}`, ""},
	} {
		d := open(t, t.TempDir())
		c := firstIntent()
		pendingAttempt(t, d, c)
		for _, part := range []string{x.first, `{"completion_tokens":30}`} {
			if err := supplement(d, c, []byte(part)); err != nil {
				t.Fatal(err)
			}
		}
		r, err := UsageReport(t.Context(), d)
		if err != nil || r.All.Total.Known != x.want || r.All.Input.Known != "120" || r.All.Output.Known != "30" {
			t.Error("未区分缺省和非法总数", err)
		}
	}
}

func TestUnsentNotInModelTotals(t *testing.T) {
	for _, state := range []string{prepared, notSent} {
		report := summarize([]attempt{{State: state, Intent: intent{Model: "trial"}}})
		if len(report.Tasks) != 1 || report.All.Count != 0 || len(report.Models) != 0 {
			t.Fatal("未接管尝试需要保留任务，不计入模型用量", state)
		}
	}
}

func TestUsageLegacyModelName(t *testing.T) {
	var rows []attempt
	var recipients []Recipient
	for _, name := range []string{"sk-sample", "SK-SAMPLE", "demo-v1"} {
		c := firstIntent()
		r := Recipient{Profile: sampleProfile(), Revision: 1}
		c.Model, r.Profile.Name = name, name
		c.Recipient = r.Fingerprint()
		recipients = append(recipients, r)
		rows = append(rows, attempt{Intent: c, State: unknown})
	}
	summary := summarize(rows)
	raw, err := json.Marshal(summary)
	if err != nil || strings.Contains(strings.ToLower(string(raw)), "sk-sample") || len(summary.Models) != 3 || summary.All.Count != 3 {
		t.Fatal("旧模型名未遮蔽或误合并", err)
	}
	for i, row := range summary.Tasks {
		r, c := recipients[i], rows[i].Intent
		if !row.Belongs(c.Step, c.Approval, c.Result, r) || row.Belongs(c.Step, c.Approval, c.Result, recipients[(i+1)%len(rows)]) || row.Model != r.ForHistory().Profile.Name {
			t.Fatal("展示名不能改变用量的原始归属")
		}
	}
}

// 同名模型也不得把真实用量累加到演示报告。空白用途沿用查询的模式。
func TestUsageLiveSeparate(t *testing.T) {
	rows := []attempt{{State: received, Intent: intent{Mode: "live", Model: "same", Step: "chat.ask", Job: "real"}, Tokens: &reading{1, 2, 3}}, {State: received, Simulation: true, Intent: intent{Mode: "isolated", Model: "same", Step: "chat.ask", Job: "test"}, Tokens: &reading{10, 20, 30}}}
	all := summarize(rows)
	if len(all.Tasks) != 2 || all.All.Count != 0 || len(all.Models) != 0 {
		t.Fatal("不同模式的尝试可以查账，但不应给出混合总数")
	}
	live, trial := all.ForMode("live"), all.ForMode("isolated")
	if live.Simulation || !trial.Simulation || live.All.Total.Known != "3" || trial.All.Total.Known != "30" || live.ForStep("dictionary.intent").Simulation || live.ForJobs(nil).Simulation || (Report{}).ForMode("live").Simulation {
		t.Fatal("筛选或空报表串用了模拟标记")
	}
}
