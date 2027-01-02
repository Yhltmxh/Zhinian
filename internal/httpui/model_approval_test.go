package httpui

import (
	"encoding/json/v2"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func modelApproval(t *testing.T, s *Server, token string, q app.IMEMaterials) app.ModelApproval {
	t.Helper()
	var v app.ModelPreview
	archiveAPI(t, s, token, "ime/model-preview", q, 200, &v)
	if v.Approved != "" || v.Ticket.Seal == "" || v.Ticket.Expires <= 0 {
		t.Fatal("预览缺少用户确认范围")
	}
	return app.ModelApproval{Decision: basis(t, s, token, "4"), Selection: q, Scope: v.Scope, Ticket: v.Ticket, Simulation: true}
}

func TestModelApprovalHTTP(t *testing.T) {
	s, token, list := wordServer(t)
	q := wordSelection(t, s, token, list)
	archiveAPI(t, s, token, "settings/models", modelCommand(), 200, nil)
	c := modelApproval(t, s, token, q)
	const path = "ime/model-approve"
	archiveAPI(t, s, "", path, c, 401, nil)
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if json.Unmarshal(raw, &data) != nil {
		t.Fatal("批准参数编码错误")
	}
	for _, key := range []string{"requestKey", "expectedRevision", "expectedIdentity", "selection", "scope", "ticket", "simulation"} {
		original := data[key]
		delete(data, key)
		archiveAPI(t, s, token, path, data, 400, nil)
		data[key] = nil
		archiveAPI(t, s, token, path, data, 400, nil)
		data[key] = original
	}
	for _, key := range []string{"recipient", "answer", "payload", "template", "outputTokens", "account", "credential", "grant", "dispatch"} {
		data[key] = "不可回传"
		if strings.Contains(archiveAPI(t, s, token, path, data, 400, nil), "不可回传") {
			t.Fatal("错误回显越界输入")
		}
		delete(data, key)
	}
	for _, bad := range []string{
		strings.Replace(string(raw), `"simulation":true`, `"simulation":true,"simulation":false`, 1),
		strings.Replace(string(raw), `"fields":[{`, `"fields":[{"text":"不可回传",`, 1),
		strings.Replace(string(raw), `"ticket":{`, `"ticket":{"send":true,`, 1),
	} {
		w := serve(s, request("POST", "/api/"+path, bad, token))
		if w.Code != 400 || strings.Contains(w.Body.String(), "不可回传") {
			t.Fatal("接受模糊批准或原始内容")
		}
	}
	bad := c
	bad.ExpectedIdentity = strings.Repeat("b", 64)
	archiveAPI(t, s, token, path, bad, 409, nil)
	bad = c
	bad.Ticket.Expires++
	archiveAPI(t, s, token, path, bad, 409, nil)
	var r policy.Receipt
	body := archiveAPI(t, s, token, path, c, 200, &r)
	if r.Revision != 4 || r.ID == "" || body != archiveAPI(t, s, token, path, c, 200, nil) {
		t.Fatal("未取得唯一回执")
	}
	var current app.PermissionView
	state := archiveAPI(t, s, token, "permissions", nil, 200, &current)
	if len(current.Grants) != 4 || current.Grants[0].ID != r.ID || current.Grants[0].Expires != c.Ticket.Expires || current.Grants[0].Count != 2 {
		t.Fatal("不能单独撤销本批")
	}
	for _, marker := range []string{"重庆银行", "PostgreSQL", "内部样本", "合成编号", "demo-id", "example.invalid", q.Note, q.Fields[0].ID, c.Scope, c.RequestKey, c.Ticket.Seal} {
		if strings.Contains(body+state, marker) {
			t.Fatal("授权清单或回执复制了输入或配置")
		}
	}
	var approved app.ModelPreview
	archiveAPI(t, s, token, "ime/model-preview", q, 200, &approved)
	if approved.Approved != r.ID {
		t.Fatal("预览未核对原批准")
	}
	bad = c
	bad.RequestKey = strings.Repeat("b", 32)
	archiveAPI(t, s, token, path, bad, 409, nil)
	revoke := app.RevokeCommand{Decision: basis(t, s, token, "5"), Grant: r.ID}
	wrong := revoke
	wrong.ExpectedIdentity = strings.Repeat("a", 64)
	archiveAPI(t, s, token, "permissions/revoke", wrong, 409, nil)
	wrong = revoke
	wrong.ExpectedRevision--
	archiveAPI(t, s, token, "permissions/revoke", wrong, 409, nil)
	for range 2 {
		archiveAPI(t, s, token, "permissions/revoke", revoke, 200, nil)
	}
	archiveAPI(t, s, token, path, c, 200, &r)
	if !r.Revoked || r.Current != 5 {
		t.Fatal("原决定恢复失效批准")
	}
	archiveAPI(t, s, token, "ime/model-preview", q, 200, &approved)
	if approved.Approved != "" {
		t.Fatal("重交重新批准")
	}
	// 演示许可没有模拟发送、结果读写或派发接口。
	archiveAPI(t, s, token, "ime/model-send", c, 404, nil)
}
