package app

import (
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 不同模式可以维护已登记的保留期限，不能代为派发、保存或取消仍有效的回答。
func TestIsolatedCleanupAfterModeChange(t *testing.T) {
	for _, step := range []string{policy.Ask, policy.Understand, trialWordStep} {
		for _, change := range []string{"expire", "stage", "access"} {
			t.Run(step+"/"+change, func(t *testing.T) {
				var a *App
				var job ModelJob
				var access, root, result string
				var expires int64
				if step == trialWordStep {
					f := trialNoteCase(t, trialObject)
					a, root = f.a, f.data
					var c ModelSubmission
					job, c = f.receive(t)
					expires = c.Ticket.Expires
					access = f.selection.Fields[1].Grant
					r, err := a.readModel(job.ID)
					if err != nil {
						t.Fatal(err)
					}
					result = r.Result
					f.replies.check(t, f.wire, 1)
				} else {
					root = t.TempDir()
					question, reply := stopSample(step)
					s := &trialReplies{answers: []string{reply}}
					var tr *model.Trial
					a, tr = testIsolated(t, root, s, true)
					defer closeApp(t, a)
					id := startSession(t, a, "isolated")
					c, v := isolatedChatPreview(t, a, id, step, question)
					job = submitIsolatedChat(t, a, c)
					r := receiveChat(t, a, job)
					result, access, expires = r.Result, r.Read, v.Ticket.Expires
					s.check(t, tr, 1)
				}
				a.Stop()
				now := time.Now()
				synctest.Test(t, func(t *testing.T) {
					time.Sleep(time.Until(now.Add(time.Second)))
					b := New(a.data)
					if change == "stage" {
						b = NewIMEDemo(a.data)
					}
					defer runWorker(t, b)()
					revokeIME(t, b, job.Approval)
					synctest.Wait()
					read := func() model.Outcome {
						out, err := model.Lookup(b.data, job.ID, job.Approval, result)
						if err != nil {
							t.Fatal(err)
						}
						return out
					}
					if !read().Staged {
						t.Fatal("换模式或仅撤派发误清了仍有权保留的回答")
					}
					switch change {
					case "access":
						revokeIME(t, b, access)
					case "stage":
						revokeIME(t, b, policy.ResponseGrant(job.Approval))
					case "expire":
						time.Sleep(time.Until(time.Unix(expires, 0).Add(-time.Second)))
						synctest.Wait()
						if !read().Staged {
							t.Fatal("尚未到原截止时间就清除了回答")
						}
						time.Sleep(time.Second)
					}
					synctest.Wait()
					if read().Staged {
						t.Fatal("当前模式没有清理另一模式已失权的暂存")
					}
					checkCleared(t, root)
					if ids, e := b.data.SnapshotIDs("results"); e != nil || len(ids) != 0 {
						t.Fatal("清理时发布了未授权建议")
					}
					if step != trialWordStep {
						if message, e := b.data.ReadSnapshot("chat", job.ID); e != nil || message.Revision != 1 {
							t.Fatal("换模式后擅自保存回答")
						}
					}
					report, err := model.UsageReport(t.Context(), b.data)
					if err != nil || report.All.Count != 1 || report.All.Total.Known != "150" {
						t.Fatal("清理改变原用量", err)
					}
				})
			})
		}
	}
}

func TestIsolatedCleanupDespiteDamagedTask(t *testing.T) {
	f := trialNoteCase(t, trialObject)
	j, _ := f.receive(t)
	a := f.a
	if _, err := a.data.SaveSnapshot("model-jobs", strings.Repeat("c", 64), 0, []byte(`{"unrelated":true}`)); err != nil {
		t.Fatal(err)
	}
	f.change(t, j, "stage")
	a.Stop()
	now := time.Now()
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(now.Add(time.Second)))
		b, err := NewIsolated(a.data, f.wire)
		if err != nil {
			t.Fatal(err)
		}
		defer runWorker(t, b)()
		checkCleared(t, f.data)
		if _, err := a.data.ReadSnapshot("model-jobs", strings.Repeat("c", 64)); err != nil {
			t.Fatal("清理改动了无关异常记录")
		}
	})
	f.replies.check(t, f.wire, 1)
}

// 真正的第二次 HTTPS 请求保持在途。旧暂存的撤销不应等到该请求返回。
func TestIsolatedCleanupDuringOtherRequest(t *testing.T) {
	f := trialNoteCase(t, trialObject)
	j, _ := f.receive(t)
	f.a.Stop()
	arrived, release, cleared := make(chan struct{}), make(chan struct{}), make(chan struct{}, 2)
	next := &trialReplies{answers: []string{"新的合成回答"}}
	a, wire := isolatedApp(t, f.a.data, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(arrived)
		select {
		case <-release:
			next.ServeHTTP(w, r)
		case <-r.Context().Done():
		}
	}))
	id := startSession(t, a, "isolated")
	c, _ := isolatedChatPreview(t, a, id, policy.Ask, "另一份请求")
	submitIsolatedChat(t, a, c)
	a.data.ObserveTestCommits(func(kind string, rev uint64) {
		if kind == "attempts" && rev == 5 {
			cleared <- struct{}{}
		}
	})
	defer a.data.ObserveTestCommits(nil)
	done := make(chan error, 1)
	go func() { done <- a.Run(t.Context()) }()
	defer func() {
		a.Stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	wait := func(ch <-chan struct{}, reason string) {
		select {
		case <-ch:
		case <-time.After(8 * time.Second):
			t.Fatal(reason)
		}
	}
	wait(arrived, "新请求未送达本机")
	revokeIME(t, a, policy.ResponseGrant(j.Approval))
	wait(cleared, "另一请求阻断已撤权的暂存清理")
	old, err := a.readModel(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	out, err := model.Lookup(a.data, j.ID, j.Approval, old.Result)
	if err != nil || out.Staged || out.State != "invalid" {
		t.Fatal("旧回答仍可用", err)
	}
	close(release)
	released = true
	wait(cleared, "新请求未正常完成")
	next.check(t, wire, 1)
	f.replies.check(t, f.wire, 1)
}
