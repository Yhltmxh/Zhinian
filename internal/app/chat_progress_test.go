package app

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 每段传完先等待页面读取进度，确保测试能识别读完整条响应后才开始显示的实现。
func TestLiveChatProgress(t *testing.T) {
	for _, action := range []string{"complete", "cancel", "revoke", "stage", "read", "store", "disconnect"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			more, end := make(chan struct{}), make(chan struct{})
			next, finish := sync.OnceFunc(func() { close(more) }), sync.OnceFunc(func() { close(end) })
			service, shutdown, err := model.NewServiceTrial(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, e := io.ReadAll(io.LimitReader(r.Body, 256<<10))
				if e != nil || !strings.Contains(string(body), `"stream":true`) {
					t.Error("没有按批准取流")
					w.WriteHeader(400)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				for i, wait := range []chan struct{}{more, end} {
					_, _ = fmt.Fprintf(w, `data: {"id":"stream-1","object":"chat.completion.chunk","model":"deepseek-flash","choices":[{"index":0,"delta":{"content":"第%d段","reasoning_content":"NEVER_KEEP"},"finish_reason":null}]}

`, i+1)
					w.(http.Flusher).Flush()
					select {
					case <-wait:
					case <-r.Context().Done():
						return
					}
				}
				if action != "complete" {
					panic(http.ErrAbortHandler)
				}
				_, _ = io.WriteString(w, `data: {"id":"stream-1","object":"chat.completion.chunk","model":"deepseek-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}

data: [DONE]

`)
			}))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(shutdown)
			root := t.TempDir()
			a := NewDeepSeek(openApp(t, root).data, service)
			defer closeApp(t, a)
			defer a.Stop()
			enableService(t, a)
			id := startSession(t, a, "live")
			other := startSession(t, a, "live")
			q := ChatQuery{Session: id, Intake: chatIntake(t, a, id), Step: policy.Ask, Stream: true, Input: chat.Input{Question: "合成流式样本"}}
			v, err := a.PreviewChat(ctx, q)
			if err != nil || !v.Stream || a.ConfirmDelivery(ctx, v) != nil {
				t.Fatal("预览未绑定接收方式", err)
			}
			c := ChatSubmission{ChatQuery: q, Decision: imeDecision(t, a), Scope: v.Scope, Ticket: v.Ticket, Dispatch: true, Stage: true, Charge: true}
			tampered := c
			tampered.Stream = false
			if _, err := a.SubmitChat(ctx, tampered); err == nil {
				t.Fatal("换协议仍可签收")
			}
			job, err := a.SubmitChat(ctx, c)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- a.runChats(ctx); close(done) }()
			defer func() { next(); finish(); <-done }()
			waitText := func(want string) ChatProgress {
				t.Helper()
				for limit := time.Now().Add(5 * time.Second); time.Now().Before(limit); {
					progress, e := a.ChatProgress(ctx, id, job.ID)
					if e == nil && progress.Active && progress.Text == want && a.ConfirmDelivery(ctx, progress) == nil {
						return progress
					}
					time.Sleep(10 * time.Millisecond)
				}
				t.Fatal("未能在结束前取到临时正文")
				return ChatProgress{}
			}
			first := waitText("第1段")
			if leak, _ := a.ChatProgress(ctx, other, job.ID); leak.Active || leak.Text != "" {
				t.Fatal("跨会话显示临时正文")
			}
			running := trialTurns(t, a, id, 1)
			if !running.Turns[0].Streaming {
				t.Fatal("未能按原任务提示页面查询进度")
			}
			ensureOmitted(t, running, "第1段", "NEVER_KEEP")
			for _, dir := range []string{"chat", "chat-jobs", "attempts"} {
				for _, raw := range sampleFiles(t, filepath.Join(root, "private", dir)) {
					if strings.Contains(raw, "第1段") || strings.Contains(raw, "NEVER_KEEP") {
						t.Fatal("临时正文或推理写入磁盘", dir)
					}
				}
			}
			next()
			second := waitText("第1段第2段")
			if a.ConfirmDelivery(ctx, first) != nil {
				t.Fatal("同一轮新增内容不应导致前一份进度冲突")
			}
			fake := second
			fake.Text = "第1"
			if a.ConfirmDelivery(ctx, fake) == nil {
				t.Fatal("批准了被篡改的片段")
			}
			switch action {
			case "cancel":
				_, err = a.CancelChat(ctx, ModelCancellation{Job: job.ID, CancelCommand: CancelCommand{RequestKey: strings.Repeat("0", 32), ExpectedRevision: 2, All: true}})
				if err != nil {
					t.Fatal(err)
				}
			case "revoke":
				revokeIME(t, a, job.Approval)
			case "stage":
				revokeIME(t, a, policy.ResponseGrant(job.Approval))
			case "read":
				revokeIME(t, a, running.Session.Read)
			case "store":
				revokeIME(t, a, running.Session.Store)
			}
			if action != "complete" && action != "disconnect" && a.ConfirmDelivery(ctx, second) == nil {
				t.Fatal("撤权后交付旧进度")
			}
			finish()
			if err = <-done; err != nil {
				t.Fatal(err)
			}
			if a.ConfirmDelivery(ctx, first) == nil {
				t.Fatal("结束后交付旧进度")
			}
			x, err := a.ChatProgress(ctx, id, job.ID)
			if x.Active || x.Text != "" {
				t.Fatal("残留临时片段")
			}
			if action == "complete" && (err != nil || x.Answer != second.Text || a.ConfirmDelivery(ctx, x) != nil) {
				t.Fatal("重查轮次前缺少可接替临时片段的已保存回答")
			}
			if action != "complete" && x.Answer != "" {
				t.Fatal("把中断的进度当成正式回答")
			}
			if err = a.runChats(ctx); err != nil || service.Handoffs() != 1 {
				t.Fatal("恢复期间重复派发", err)
			}
			if action == "read" {
				if _, err := a.ChatTurns(ctx, id); err == nil {
					t.Fatal("撤销阅读后仍能重开")
				}
				return
			}
			view := trialTurns(t, a, id, 1)
			if view.Turns[0].Streaming {
				t.Fatal("结束后仍提示读取进度")
			}
			ensureOmitted(t, view, "NEVER_KEEP")
			if action == "complete" {
				if view.Turns[0].Answer != second.Text || view.Usage.All.Total.Known != "12" {
					t.Fatal("未归并成单次正式答复与用量")
				}
			} else if view.Turns[0].Answer != "" || view.Turns[0].Task.State != "unknown" {
				t.Fatal("中断后错误交付残篇")
			}
			if action == "disconnect" {
				// 改走非流式手动预览仍要查同一次送达不明，不能借换入口再次计费。
				q.Session, q.Intake, q.Stream = other, chatIntake(t, a, other), false
				p, err := a.PreviewChat(ctx, q)
				if err != nil || !p.Pending || p.Stream {
					t.Fatal("切换响应方式绕开未决限制", err)
				}
			}
		})
	}
}
