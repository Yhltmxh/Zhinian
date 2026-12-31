package httpui

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func offlineServer(t *testing.T) (*Server, string, app.IMERef, app.ModelSubmission) {
	t.Helper()
	base := t.TempDir()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	for _, dir := range []string{"vault", "output"} {
		if err := os.Mkdir(filepath.Join(base, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, "vault", "合成编号.md"), []byte(wordNote), 0600); err != nil {
		t.Fatal(err)
	}
	s, token := demoWordServer(t, base)
	first := imeSaveRead(t, s, token, app.IMERef{}, "456", wordFirst)
	var places app.Locations
	archiveAPI(t, s, token, "directories", nil, 200, &places)
	var grant policy.Receipt
	archiveAPI(t, s, token, "permissions/directory", app.DirectoryCommand{Decision: basis(t, s, token, "1"), Kind: "vault", ID: places.Vault.ID}, 200, &grant)
	material := wordSelection(t, s, token, app.IMENoteList{ID: places.Vault.ID, Read: grant.ID})
	return s, token, first, offlineRequest(t, s, token, material)
}

func offlineRequest(t *testing.T, s *Server, token string, q app.IMEMaterials) app.ModelSubmission {
	t.Helper()
	archiveAPI(t, s, token, "settings/models", modelCommand(), 200, nil)
	cmd := app.ModelSubmission{ModelApproval: modelApproval(t, s, token, q), Dispatch: true}
	cmd.RequestKey = strings.Repeat("d", 32)
	return cmd
}

func startOfflineWorker(t *testing.T, s *Server) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- s.App.Run(t.Context()) }()
	t.Cleanup(func() {
		s.App.Stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

func waitOffline(t *testing.T, s *Server, id string) app.ModelJobs {
	t.Helper()
	end := time.Now().Add(30 * time.Second)
	for time.Now().Before(end) {
		panel, err := s.App.ListModelJobs(t.Context())
		if err != nil || len(panel.Jobs) != 1 || panel.Jobs[0].ID != id {
			t.Fatal("缺原任务", err)
		}
		switch panel.Jobs[0].State {
		case "queued", "running":
			time.Sleep(10 * time.Millisecond)
		case "waiting_review":
			if panel.Usage.All.Count != 1 || panel.Usage.All.Total.Known != "150" || panel.Jobs[0].Revision != 3 {
				t.Fatal("任务进度或用量不符")
			}
			return panel
		default:
			t.Fatal("未取得合法合成回答", panel.Jobs[0].State)
		}
	}
	t.Fatal("等待后台完成超时")
	return app.ModelJobs{}
}

func TestOfflineJobsHTTP(t *testing.T) {
	s, token, first, cmd := offlineServer(t)
	for _, path := range []string{"ime/model-jobs", "ime/model-cancel", "ime/model-candidates"} {
		archiveAPI(t, s, "", path, struct{}{}, 401, nil)
		archiveAPI(t, s, token, path, map[string]any{"answer": "禁止回显"}, 400, nil)
	}
	var panel app.ModelJobs
	archiveAPI(t, s, token, "ime/model-jobs", nil, 200, &panel)
	if !panel.Simulation || len(panel.Jobs) != 0 || panel.Usage.All.Count != 0 {
		t.Fatal("提前登记")
	}
	raw, err := json.Marshal(cmd)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(string(raw), `"dispatch":true`, `"dispatch":false`, 1), strings.Replace(string(raw), `"dispatch":true`, `"dispatch":null`, 1), strings.Replace(string(raw), "{", `{"fields":"禁止回显",`, 1)} {
		w := serve(s, request("POST", "/api/ime/model-jobs", bad, token))
		if w.Code != 400 || strings.Contains(w.Body.String(), "禁止回显") {
			t.Fatal("接受外加字段或非法命令", w.Code)
		}
	}
	var j app.ModelJob
	a := archiveAPI(t, s, token, "ime/model-jobs", cmd, 202, &j)
	if a != archiveAPI(t, s, token, "ime/model-jobs", cmd, 202, nil) || j.Revision != 1 {
		t.Fatal("重交回执不符")
	}
	check := app.ModelReview{Job: j.ID, Against: first}
	archiveAPI(t, s, token, "ime/model-candidates", check, 409, nil)
	archiveAPI(t, s, token, "ime/model-candidates", map[string]any{"job": j.ID, "against": map[string]any{}}, 400, nil)
	cancel := app.ModelCancellation{Job: j.ID, CancelCommand: app.CancelCommand{RequestKey: strings.Repeat("f", 32), ExpectedRevision: 1, All: true}}
	archiveAPI(t, s, token, "ime/model-cancel", cancel, 200, &j)
	if !j.Cancelled {
		t.Fatal("未取消")
	}
	archiveAPI(t, s, token, "ime/model-cancel", cancel, 200, nil)
	cancel.RequestKey = strings.Repeat("c", 32)
	archiveAPI(t, s, token, "ime/model-cancel", cancel, 409, nil)
	archiveAPI(t, s, token, "ime/model-jobs", nil, 200, &panel)
	if len(panel.Jobs) != 1 || panel.Jobs[0] != j || panel.Usage.All.Count != 0 {
		t.Fatal("取消进度不符")
	}
}

func TestOfflineAcrossEntrypoints(t *testing.T) {
	for _, fromGo := range []bool{true, false} {
		s, token, first, c := offlineServer(t)
		ctx := t.Context()
		var j app.ModelJob
		var err error
		if fromGo {
			j, err = s.App.SubmitModel(ctx, c)
		} else {
			archiveAPI(t, s, token, "ime/model-jobs", c, 202, &j)
		}
		if err != nil {
			t.Fatal(err)
		}
		// 关闭原页面的会话，重新配对。已签收任务不靠旧页面的上下文继续执行。
		s.mu.Lock()
		delete(s.sessions, token)
		s.mu.Unlock()
		startOfflineWorker(t, s)
		expected := waitOffline(t, s, j.ID)
		archiveAPI(t, s, token, "ime/model-jobs", nil, 401, nil)
		var code string
		s.display = func(value string) error { code = value; return nil }
		if err := s.PairingCode(); err != nil {
			t.Fatal(err)
		}
		token = paired(t, s, code)
		var panel app.ModelJobs
		body := archiveAPI(t, s, token, "ime/model-jobs", nil, 200, &panel)
		if len(panel.Jobs) != 1 || panel.Jobs[0] != expected.Jobs[0] || panel.Usage.Tasks[0].Attempt != expected.Usage.Tasks[0].Attempt || panel.Usage.All.Total.Known != "150" {
			t.Fatal("两端进度不一致")
		}
		for _, part := range []string{"重庆", "PostgreSQL", "内部样本", "正文", "znpg", "cost", c.Ticket.Seal} {
			if strings.Contains(body, part) {
				t.Fatal("进度包含未授权内容")
			}
		}
		review := app.ModelReview{Job: j.ID, Against: first}
		var v app.IMECandidates
		if fromGo {
			archiveAPI(t, s, token, "ime/model-candidates", review, 200, &v)
		} else {
			v, err = s.App.ModelCandidates(ctx, review)
		}
		// HTTP 端已在响应前检查。只有 Go 原值持有不可序列化的移交依据。
		if err != nil || len(v.Items) != 2 || v.Mode != "offline" || v.Task != j.ID || !fromGo && s.App.ConfirmDelivery(ctx, v) != nil {
			t.Fatal("接手候选失败", err)
		}
		v = authorizeResult(t, s, token, app.IMECandidateQuery{IMEInput: v.IMEInput, Against: first}, "78")
		decision := app.IMEReview{IMEInput: v.IMEInput, ID: v.ID, Read: v.Read, Store: v.Store, Revision: v.Revision, Item: 2, Choice: "hold", RequestKey: strings.Repeat("9", 32)}
		if fromGo {
			archiveAPI(t, s, token, "ime/review", decision, 200, nil)
		} else if _, err := s.App.ReviewIME(ctx, decision); err != nil {
			t.Fatal(err)
		}
		opposite := decision
		opposite.Choice = "reject"
		opposite.RequestKey = strings.Repeat("e", 32)
		archiveAPI(t, s, token, "ime/review", opposite, 409, nil)
		if _, err := s.App.ReviewIME(ctx, opposite); !errors.Is(err, app.ErrConflict) {
			t.Fatal("旧修订覆盖决定", err)
		}
		archiveAPI(t, s, token, "ime/model-candidates", review, 200, &v)
		if v.Items[1].State != "held" || v.Revision != 1 {
			t.Fatal("暂缓决定不一致")
		}
		if current, err := s.App.SubmitModel(ctx, c); err != nil || current != panel.Jobs[0] {
			t.Fatal("跨入口重交产生新任务", err)
		}
		waitOffline(t, s, j.ID)
	}
}
