package httpui

import (
	"encoding/json/v2"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func wordServer(t *testing.T) (*Server, string, app.IMENoteList) {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := t.TempDir()
	dir := filepath.Join(root, "vault")
	if os.Mkdir(dir, 0700) != nil || os.WriteFile(filepath.Join(dir, "合成编号.md"), []byte("---\ntitle: 重庆银行接口联调\ntags: [PostgreSQL, 内部样本]\naliases: [别名]\n---\n# 正文标题"), 0600) != nil {
		t.Fatal("合成主库准备失败")
	}
	s, token := taskServer(t, root)
	t.Cleanup(s.App.Stop)
	var places app.Locations
	archiveAPI(t, s, token, "directories", nil, 200, &places)
	cmd := app.DirectoryCommand{Decision: basis(t, s, token, "1"), Kind: "vault", ID: places.Vault.ID}
	var grant policy.Receipt
	archiveAPI(t, s, token, "permissions/directory", cmd, 200, &grant)
	return s, token, app.IMENoteList{ID: cmd.ID, Read: grant.ID}
}

func TestIMENoteHTTP(t *testing.T) {
	s, token, list := wordServer(t)
	archiveAPI(t, s, "", "ime/notes", list, 401, nil)
	check := func(w *httptest.ResponseRecorder, status int) {
		t.Helper()
		if w.Code != status || strings.Contains(w.Body.String(), "不应回传") {
			t.Fatal("错误交付", w.Code)
		}
	}
	raw, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	r := request("POST", "/api/ime/notes", string(raw), token)
	r.Header.Set("Origin", "https://example.invalid")
	check(serve(s, r), 403)
	var notes app.IMENotes
	response := archiveAPI(t, s, token, "ime/notes", list, 200, &notes)
	if len(notes.Items) != 1 || strings.Contains(response, "重庆") || strings.Contains(response, "内部样本") {
		t.Fatal("导航泄漏属性")
	}
	q := app.IMENote{Read: list.Read, Note: notes.Items[0].ID}
	var fields app.IMEFields
	response = archiveAPI(t, s, token, "ime/fields", q, 200, &fields)
	if len(fields.Fields) != 3 || strings.Contains(response, "别名") || strings.Contains(response, "正文") {
		t.Fatal("混入笔记其他内容")
	}
	permit := app.IMEFieldPermit{IMENote: q, Field: fields.Fields[0].ID, Decision: basis(t, s, token, "2")}
	raw, err = json.Marshal(permit)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(string(raw), `"expectedRevision":1,`, "", 1),
		strings.Replace(string(raw), "{", "{\"text\":\"不应回传\",", 1),
		strings.Replace(string(raw), "{", "{\"field\":null,", 1),
	} {
		check(serve(s, request("POST", "/api/ime/allow-field", bad, token)), 400)
	}
	var receipt policy.Receipt
	archiveAPI(t, s, token, "ime/allow-field", permit, 200, &receipt)
	selection := app.IMEMaterials{IMENote: q, Fields: []app.IMEFieldRef{{ID: permit.Field, Grant: receipt.ID}}}
	var preview app.IMEFields
	response = archiveAPI(t, s, token, "ime/materials", selection, 200, &preview)
	if len(preview.Fields) != 1 || preview.Fields[0].Text != "重庆银行接口联调" || strings.Contains(response, "内部样本") || strings.Contains(response, "PostgreSQL") || strings.Contains(response, "合成编号") {
		t.Fatal("未按所选字段展示")
	}
	// 入口、词表和命令解码各验一次会话，第四次在响应编码后、业务移交前。
	revokeOnCheck(t, s, token, receipt.ID, 4)
	if response := archiveAPI(t, s, token, "ime/materials", selection, 403, nil); strings.Contains(response, "重庆") {
		t.Fatal("编码后仍交付已撤销的属性")
	}
	s.now = time.Now
	archiveAPI(t, s, token, "ime/materials", selection, 403, nil)
}

func TestIMENoteListDelivery(t *testing.T) {
	s, _, q := wordServer(t)
	ctx := t.Context()
	v, err := s.App.ListIMENotes(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	cmd := app.RevokeCommand{Decision: app.Decision{RequestKey: strings.Repeat("b", 32), ExpectedRevision: v.Head.Revision, ExpectedIdentity: v.Head.Identity}, Grant: q.Read}
	r, err := s.App.Revoke(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	v.Head.Revision = r.Current
	if s.App.ConfirmDelivery(ctx, v) == nil {
		t.Fatal("替换修订后交付了旧主库清单")
	}
}
