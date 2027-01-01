package app

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 生成缺字段的消息副本。省略历史与显式空数组能解出等值输入，
// 但前者不是签收时保存的原件。返回两次换位操作供测试精确安排时点。
func incompleteTurn(t *testing.T, a *App, data, job string) (func(), func()) {
	t.Helper()
	root := filepath.Dir(data)
	path := filepath.Join(data, "private", "chat", job)
	saved, broken := filepath.Join(root, "original"), filepath.Join(root, "incomplete")
	original, e := a.data.ReadSnapshot("chat", job)
	var row chat.Record
	if e != nil || json.Unmarshal(original.Body, &row) != nil {
		t.Fatal("缺少本轮输入", e)
	}
	move := func(from, to string) {
		t.Helper()
		if e := os.Rename(from, to); e != nil {
			t.Fatal(e)
		}
	}
	move(path, saved)
	if original.Revision == 2 {
		row.Answer = ""
		raw, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = a.data.SaveSnapshot("chat", job, 0, raw); err != nil {
			t.Fatal(err)
		}
	}
	body := strings.Replace(string(original.Body), `,"history":[]`, "", 1)
	if body == string(original.Body) {
		t.Fatal("未改变原消息编码")
	}
	if _, e = a.data.SaveSnapshot("chat", job, original.Revision-1, []byte(body)); e != nil {
		t.Fatal(e)
	}
	restore := func() { move(path, broken); move(saved, path) }
	restore()
	return func() { move(path, saved); move(broken, path) }, restore
}

func TestIsolatedChatSourceBeforeTransfer(t *testing.T) {
	for _, source := range []string{"question", "intent", "history", "unselected"} {
		for _, when := range []string{"queued", "prepared", "sending"} {
			t.Run(source+"/"+when, func(t *testing.T) {
				data := filepath.Join(t.TempDir(), "data")
				ctx := t.Context()
				s := &trialReplies{answers: []string{"首轮答复", "新答复"}}
				a, wire := testIsolated(t, data, s, true)
				defer closeApp(t, a)
				defer a.Stop()
				id := startSession(t, a, "isolated")
				step, question := policy.Ask, "合成追问"
				var victim string
				var history []string
				expected := 0
				if source == "intent" {
					step, question = policy.Understand, "查找测试"
				} else if source == "history" || source == "unselected" {
					first, _ := isolatedChatPreview(t, a, id, policy.Ask, "独立首问")
					victim = submitIsolatedChat(t, a, first).ID
					if e := a.runChats(ctx); e != nil {
						t.Fatal(e)
					}
					expected++
					if source == "history" {
						history = []string{victim}
					}
				}
				q, _ := isolatedChatPreview(t, a, id, step, question, history...)
				job := submitIsolatedChat(t, a, q)
				if victim == "" {
					victim = job.ID
				}
				change, restore := incompleteTurn(t, a, data, victim)
				moved := false
				if when == "queued" {
					change()
					moved = true
				} else {
					rev := map[string]uint64{"prepared": 1, "sending": 2}[when]
					a.data.ObserveTestCommits(func(area string, n uint64) {
						if area == "attempts" && n == rev && !moved {
							change()
							moved = true
						}
					})
				}
				if e := a.runChats(ctx); e != nil {
					t.Fatal(e)
				}
				a.data.ObserveTestCommits(nil)
				if !moved {
					t.Fatal("未在预期时点切换合成消息")
				}
				state := "not_sent"
				if source == "unselected" {
					expected++
					state = "completed"
				}
				r, e := a.readChatJob(job.ID)
				if e != nil || r.Job.State != state {
					t.Error("未按选中的材料核实派发条件", r.Job.State, e)
				}
				s.check(t, wire, expected)
				restore()
				if e = a.runChats(ctx); e != nil {
					t.Fatal(e)
				}
				s.check(t, wire, expected)
				report, e := model.UsageReport(ctx, a.data)
				if e != nil || report.All.Count != expected || report.All.Uncertain != 0 {
					t.Fatal("未派发的请求产生用量", e)
				}
				view, e := a.ChatTurns(ctx, id)
				if e != nil || a.ConfirmDelivery(ctx, view) != nil || view.Turns[len(view.Turns)-1].Task.State != state {
					t.Fatal("放回原件后重复派发或进度丢失", e)
				}
			})
		}
	}
}

// 已取得回答但还未提交会话。所选首轮待核时保留有权暂存，放回后只续验原追问。
func TestIsolatedSelectedTurnAtCommit(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	ctx := t.Context()
	s := &trialReplies{answers: []string{"原回答甲", "原回答乙"}}
	a, wire := testIsolated(t, data, s, true)
	defer closeApp(t, a)
	defer a.Stop()
	id := startSession(t, a, "isolated")
	q, _ := isolatedChatPreview(t, a, id, policy.Ask, "首问")
	first := submitIsolatedChat(t, a, q)
	if e := a.runChats(ctx); e != nil {
		t.Fatal(e)
	}
	q, _ = isolatedChatPreview(t, a, id, policy.Ask, "追问", first.ID)
	next := submitIsolatedChat(t, a, q)
	r := receiveChat(t, a, next)
	req, turn, e := a.restoreChat(ctx, r)
	if e != nil {
		t.Fatal(e)
	}
	answer, stage, e := model.ReadResponse(ctx, a.data, a.policy, req)
	if e != nil || answer != "原回答乙" {
		t.Fatal("不能取得原答", e)
	}
	change, restore := incompleteTurn(t, a, data, first.ID)
	change()
	turn.Answer = answer
	msg := chat.Record{Session: id, Turn: turn}
	if e = msg.SaveStaged(ctx, a.data, a.policy, r.Store, stage); e == nil {
		t.Error("上文待核时仍能保存")
	}
	snap, e := a.data.ReadSnapshot("chat", next.ID)
	if e != nil || snap.Revision != 1 {
		t.Fatal("追问不再是原首代", e)
	}
	a.checkResponses(ctx)
	out, e := model.Lookup(a.data, next.ID, next.Approval, r.Result)
	if e != nil || !out.Staged || !a.cleanupPending {
		t.Fatal("上文待核时提前丢弃原答", e)
	}
	restore()
	for range 2 {
		if e = a.runChats(ctx); e != nil {
			t.Fatal(e)
		}
		a.checkResponses(ctx)
	}
	got := trialTurns(t, a, id, 2)
	if got.Turns[1].Answer != answer || got.Usage.All.Total.Known != "302" || a.cleanupPending {
		t.Fatal("缺少原追问结果或用量")
	}
	checkClearedAttempts(t, data, 2)
	s.check(t, wire, 2)
}
