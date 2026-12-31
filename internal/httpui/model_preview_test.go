package httpui

import (
	"encoding/json/v2"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

func TestModelPreviewHTTP(t *testing.T) {
	s, token, list := wordServer(t)
	q := wordSelection(t, s, token, list)
	const path = "ime/model-preview"
	archiveAPI(t, s, "", path, q, 401, nil)
	archiveAPI(t, s, token, path, q, 400, nil)
	archiveAPI(t, s, token, "settings/models", modelCommand(), 200, nil)
	raw, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"body", "template", "recipient", "endpoint", "simulation", "credential"} {
		r := request("POST", "/api/"+path, strings.Replace(string(raw), "{", `{"`+field+`":"未核对",`, 1), token)
		if w := serve(s, r); w.Code != 400 || strings.Contains(w.Body.String(), "未核对") {
			t.Fatal("接受或回显自填请求")
		}
	}
	var v app.ModelPreview
	data := archiveAPI(t, s, token, path, q, 200, &v)
	if !strings.Contains(data, `{"ref":"s1","field":"title","text":"重庆银行接口联调"}`) || !v.Simulation || len(v.Fields) != 2 || v.Fields[0].Text != "重庆银行接口联调" || v.Fields[1].Text != "PostgreSQL" || v.Recipient.Profile.Name != "demo-v1" || v.Template.Version == "" {
		t.Fatal("未交付指定内容和接收方")
	}
	for _, banned := range []string{"内部样本", "别名", "合成编号", "正文", q.Read, q.Note, q.Fields[0].ID, "ZHINIAN-OFFLINE-", "credential"} {
		if strings.Contains(data, banned) {
			t.Fatal("预览含非选中内容或内部材料")
		}
	}
	revokeOnCheck(t, s, token, q.Fields[0].Grant, 4)
	if data := archiveAPI(t, s, token, path, q, 403, nil); strings.Contains(data, "重庆") || strings.Contains(data, "demo-v1") {
		t.Fatal("撤权后交付预览")
	}
}
