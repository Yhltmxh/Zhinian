package httpui

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/model"
)

func testDecision(t *testing.T, a *app.App, key string) app.Decision {
	t.Helper()
	v, err := a.Permissions()
	if err != nil {
		t.Fatal(err)
	}
	return app.Decision{RequestKey: strings.Repeat(key, 32), ExpectedIdentity: v.Head.Identity, ExpectedRevision: v.Head.Revision}
}

// 从 Go 核对并预览。交给哪个入口签收都只能使用本次命令，不能拿显示文字另组模型报文。
func previewFromGo(t *testing.T, a *app.App) app.ChatSubmission {
	return previewWithMode(t, a, "isolated")
}

func previewWithMode(t *testing.T, a *app.App, mode string) app.ChatSubmission {
	t.Helper()
	ctx := t.Context()
	p := model.Profile{Provider: "DeepSeek", Name: "deepseek-flash", Endpoint: "https://api.deepseek.com/chat/completions", Account: "trial", Protocol: "chat-completions", ContextTokens: 65536, OutputTokens: 2048}
	if _, err := a.SetModelSettings(ctx, app.ModelChange{RequestKey: strings.Repeat("9", 32), Profiles: model.Profiles{Global: p}}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ChangeModelKey(ctx, app.KeyChange{Live: mode == "live", Revision: 1, Slot: "global", Action: "memory"}); err != nil {
		t.Fatal(err)
	}
	id, err := a.StartChat(ctx, app.ChatStart{Mode: mode, Decision: testDecision(t, a, "1")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.AllowChatRead(ctx, app.ChatRead{Session: id, Decision: testDecision(t, a, "2")}); err != nil {
		t.Fatal(err)
	}
	in, err := a.AllowChatInput(ctx, app.ChatRead{Session: id, Decision: testDecision(t, a, "3")})
	if err != nil {
		t.Fatal(err)
	}
	q := app.ChatQuery{Session: id, Step: "chat.ask", Intake: in.ID}
	q.Question, q.History = goQuestion, []string{}
	v, err := a.PreviewChat(ctx, q)
	if err != nil || a.ConfirmDelivery(ctx, v) != nil || len(v.Messages) != 2 || v.Messages[1].Content != goQuestion {
		t.Fatal("无法核对本机问答预览", err)
	}
	return app.ChatSubmission{ChatQuery: q, Decision: testDecision(t, a, "4"), Scope: v.Scope, Ticket: v.Ticket, Stage: true, Dispatch: true, Charge: mode == "live"}
}

func waitConversation(t *testing.T, a *app.App, id string, n int) app.ChatView {
	t.Helper()
	until := time.Now().Add(30 * time.Second)
	for time.Now().Before(until) {
		v, err := a.ChatTurns(t.Context(), id)
		if err != nil || len(v.Turns) != n {
			t.Fatal("未查回原轮次", err)
		}
		switch v.Turns[n-1].Task.State {
		case "queued", "running":
			time.Sleep(10 * time.Millisecond)
		case "completed":
			if a.ConfirmDelivery(t.Context(), v) != nil || len(v.Usage.Tasks) != n {
				t.Fatal("原轮次与尝试不符")
			}
			return v
		default:
			t.Fatal("离线回答未落稳", v.Turns[n-1].Task.State)
		}
	}
	t.Fatal("核对会话超时")
	return app.ChatView{}
}

// 工作台签收，Go 入口接手，重新配对从 HTTP 读原答。零请求的分支也要实际核对传输和服务计数。
func TestDeepSeekHTTPHandoff(t *testing.T) {
	for _, mode := range []string{"isolated", "live"} {
		t.Run(mode, func(t *testing.T) { checkHTTPHandoff(t, mode) })
	}
}

func checkHTTPHandoff(t *testing.T, mode string) {
	d, err := local.OpenData(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if d.Close() != nil {
			t.Error("释放临时数据失败")
		}
	})
	sample := "http"
	if mode == "live" {
		sample = "service-http"
	}
	a, f := newReceiver(t, d, sample)
	var pin string
	s := New(host, func(code string) error { pin = code; return nil })
	s.App = a
	login := func() string {
		if s.PairingCode() != nil {
			t.Fatal("无法生成本机配对码")
		}
		return paired(t, s, pin)
	}
	token := login()
	cmd := previewWithMode(t, a, mode)
	raw, err := json.Marshal(cmd)
	if err != nil {
		t.Fatal("无法生成提交")
	}
	send := func(body, auth string) *httptest.ResponseRecorder {
		req := request("POST", "/api/chat/send", body, auth)
		req.Header.Set("X-Zhinian-Upload", cmd.Intake)
		req.Header.Set("X-Zhinian-Preview", cmd.Ticket.Seal)
		req.Header.Set("X-Zhinian-Chat", cmd.Session)
		return serve(s, req)
	}
	if send(string(raw), "").Code != 401 {
		t.Fatal("未配对就能提交")
	}
	field := "stage"
	if mode == "live" {
		field = "charge"
	}
	// 不依赖字段序列化顺序。先确认原值，再构造缺项、拒绝、空值、越界与重复字段。
	for i, change := range []string{"", `,"FIELD":false`, `,"FIELD":null`, `,"FIELD":true,"target":"任意地址"`, `,"FIELD":true,"FIELD":true`} {
		var body map[string]jsontext.Value
		if json.Unmarshal(raw, &body) != nil || string(body[field]) != "true" {
			t.Fatal("基准缺少本次确认")
		}
		delete(body, field)
		without, e := json.Marshal(body)
		if e != nil {
			t.Fatal(e)
		}
		bad := strings.TrimSuffix(string(without), "}") + strings.ReplaceAll(change, "FIELD", field) + "}"
		w := send(bad, token)
		if w.Code != []int{403, 403, 400, 400, 400}[i] || strings.Contains(w.Body.String(), goQuestion) {
			t.Fatal("缺项或自填目标仍签收，或回显原文", w.Code)
		}
		if send(string(raw), token).Code != 403 {
			t.Fatal("旧票据可以重复接收确认正文")
		}
		// HTTP 在读正文前即消费该次确认。每个反例后重新申请接收和预览，确保真正检查每个字段。
		in, e := a.AllowChatInput(t.Context(), app.ChatRead{Session: cmd.Session, Decision: testDecision(t, a, string("5678a"[i]))})
		if e != nil {
			t.Fatal(e)
		}
		cmd.Intake = in.ID
		v, e := a.PreviewChat(t.Context(), cmd.ChatQuery)
		if e != nil || a.ConfirmDelivery(t.Context(), v) != nil {
			t.Fatal("重开预览失败", e)
		}
		cmd.Scope, cmd.Ticket, cmd.Decision = v.Scope, v.Ticket, testDecision(t, a, "4")
		raw, err = json.Marshal(cmd)
		if err != nil {
			t.Fatal(err)
		}
	}
	var signed app.ModelJob
	w := send(string(raw), token)
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &signed) != nil || signed.State != "queued" || strings.Contains(w.Body.String(), goQuestion) {
		t.Fatal("缺少独立签收回执", w.Code)
	}
	f.check(t, 0)
	startOfflineWorker(t, s)
	v := waitConversation(t, a, cmd.Session, 1)
	if v.Usage.Simulation != (mode == "isolated") || v.Turns[0].Task.ID != signed.ID || v.Turns[0].Answer != goReply || v.Usage.All.Total.Known != "99" {
		t.Fatal("Go 接手改变原任务")
	}
	if again, e := a.SubmitChat(t.Context(), cmd); e != nil || again != v.Turns[0].Task {
		t.Fatal("签收回执丢失后重查失败", e)
	}
	var back app.ChatView
	rawView := archiveAPI(t, s, login(), "chat/turns", map[string]string{"session": cmd.Session}, 200, &back)
	if len(back.Turns) != 1 || back.Turns[0].Answer != goReply || back.Usage.Tasks[0].Attempt != v.Usage.Tasks[0].Attempt || strings.Contains(rawView, "NEVER_KEEP_TRACE") || strings.Contains(rawView, "ZHINIAN-OFFLINE-") {
		t.Fatal("重配对后回答或尝试不符")
	}
	f.check(t, 1)
}
