package httpui

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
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

func TestNotePreviewCapacityHTTP(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	if os.Mkdir(filepath.Join(root, "vault"), 0700) != nil || os.WriteFile(filepath.Join(root, "vault", "合成编号.md"), []byte(wordNote), 0600) != nil {
		t.Fatal("合成主库准备失败")
	}
	d, err := local.OpenData(root)
	if err != nil {
		t.Fatal(err)
	}
	var code string
	s := New(host, func(c string) error { code = c; return nil })
	s.App = app.New(d)
	t.Cleanup(func() {
		s.App.Stop()
		if err := d.Close(); err != nil {
			t.Error(err)
		}
	})
	if err = s.PairingCode(); err != nil {
		t.Fatal(err)
	}
	token := paired(t, s, code)
	var locations app.Locations
	archiveAPI(t, s, token, "directories", nil, 200, &locations)
	var grant policy.Receipt
	archiveAPI(t, s, token, "permissions/directory", app.DirectoryCommand{Decision: basis(t, s, token, "1"), Kind: "vault", ID: locations.Vault.ID}, 200, &grant)
	q := wordSelection(t, s, token, app.IMENoteList{ID: locations.Vault.ID, Read: grant.ID})
	c := modelCommand()
	p := c["profiles"].(map[string]any)["global"].(map[string]any)
	p["provider"], p["endpoint"], p["name"] = "DeepSeek", "https://api.deepseek.com/chat/completions", "deepseek-flash"
	p["contextTokens"], p["outputTokens"] = 1024, 1023
	archiveAPI(t, s, token, "settings/models", c, 200, nil)
	if _, err = model.SetKey(t.Context(), d, model.KeyChange{Revision: 1, Slot: "global", Action: "memory"}, local.TrialKey()); err != nil {
		t.Fatal(err)
	}
	if raw := archiveAPI(t, s, token, "ime/model-preview", q, 413, nil); strings.Contains(raw, "重庆") {
		t.Fatal("拒绝超限请求仍回显内容")
	}
}
