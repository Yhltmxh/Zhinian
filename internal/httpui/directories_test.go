package httpui

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
)

func TestBrowseMountedDirectory(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := t.TempDir()
	dir := filepath.Join(root, "vault")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "人工.md")
	raw := "# 本机文件\n\n不会装入清单的测试文字。\r\n"
	if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	s, token := taskServer(t, root)
	defer s.App.Stop()
	var places app.Locations
	result := archiveAPI(t, s, token, "directories", nil, 200, &places)
	if places.Vault.Name != "vault" || places.Vault.ID == "" || places.Sources.ID != "" || strings.Contains(result, root) || strings.Contains(result, "人工") {
		t.Fatal("未获准的目录信息越界")
	}
	cmd := app.DirectoryCommand{Decision: basis(t, s, token, "1"), Kind: "vault", ID: places.Vault.ID}
	b, err := json.Marshal(cmd)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(string(b), `"expectedRevision":0,`, "", 1),
		strings.Replace(string(b), `"kind":"vault"`, `"kind":"vault","path":"秘密"`, 1),
	} {
		w := serve(s, request("POST", "/api/permissions/directory", bad, token))
		if w.Code != 400 || strings.Contains(w.Body.String(), "秘密") {
			t.Fatal("允许缺失的修订或任意路径", w.Code)
		}
	}
	var grant struct {
		ID string `json:"id"`
	}
	archiveAPI(t, s, token, "permissions/directory", cmd, 200, &grant)
	query := app.ScanCommand{ID: cmd.ID, Kind: cmd.Kind, Grant: grant.ID}
	var listed app.DirectoryView
	text := archiveAPI(t, s, token, "directories/scan", query, 200, &listed)
	if listed.ID != cmd.ID || listed.Grant != grant.ID || len(listed.Notes) != 1 || listed.Page != nil || strings.Contains(text, "测试文字") || strings.Contains(text, root) {
		t.Fatal("清单泄露或范围错误")
	}
	query.Selected = "人工.md"
	archiveAPI(t, s, token, "directories/scan", query, 400, nil)
	query.Selected = listed.Notes[0].ID
	var opened app.DirectoryView
	archiveAPI(t, s, token, "directories/scan", query, 200, &opened)
	if opened.Page == nil || opened.Page.ID != query.Selected || opened.Page.Text != raw {
		t.Fatal("没有原样打开")
	}
	calls := 0
	s.now = func() time.Time {
		calls++
		if calls > 2 {
			return time.Now().Add(time.Hour)
		}
		return time.Now()
	}
	if strings.Contains(archiveAPI(t, s, token, "directories/scan", query, 401, nil), "测试文字") {
		t.Fatal("扫描期间配对失效仍交付")
	}
	s.now = time.Now
	if err := os.WriteFile(file, []byte("另一个版本"), 0600); err != nil {
		t.Fatal(err)
	}
	archiveAPI(t, s, token, "directories/scan", query, 409, nil)
	query.Selected = ""
	archiveAPI(t, s, token, "directories/scan", query, 200, &listed)
	query.Selected = listed.Notes[0].ID
	revokeOnCheck(t, s, token, grant.ID, 3)
	if response := archiveAPI(t, s, token, "directories/scan", query, 403, nil); response != `{"error":"denied"}` {
		t.Fatal("扫描完成后撤权仍返回磁盘内容")
	}
	s.now = time.Now
	archiveAPI(t, s, token, "directories/scan", query, 403, nil)
}

func TestFollowLinkRequiresSameOriginAndUniqueTarget(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := t.TempDir()
	dir := filepath.Join(root, "vault")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name+".md"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("入口", "[[其他]] [[笔记]]")
	write("笔记", "---\nzn_id: N8\n---\n原目标")
	s, token := taskServer(t, root)
	defer s.App.Stop()
	var places app.Locations
	archiveAPI(t, s, token, "directories", nil, 200, &places)
	cmd := app.DirectoryCommand{Decision: basis(t, s, token, "1"), Kind: "vault", ID: places.Vault.ID}
	var grant struct {
		ID string `json:"id"`
	}
	archiveAPI(t, s, token, "permissions/directory", cmd, 200, &grant)
	query := map[string]any{"id": cmd.ID, "kind": cmd.Kind, "grant": grant.ID}
	var listed app.DirectoryView
	archiveAPI(t, s, token, "directories/scan", query, 200, &listed)
	if len(listed.Notes) != 2 || listed.Notes[0].Path != "入口.md" {
		t.Fatal("未获得入口与笔记")
	}
	from, target := listed.Notes[0].ID, listed.Notes[1].ID
	via := map[string]any{"from": from, "number": 2}
	query["via"] = via
	check := func(code int) {
		t.Helper()
		response := archiveAPI(t, s, token, "directories/scan", query, code, nil)
		if strings.Contains(response, "原目标") != (code == 200) {
			t.Fatal("没有按链接状态决定是否交付")
		}
	}
	check(400)
	query["selected"] = target
	check(200)
	via["from"] = "入口.md"
	check(400)
	via["from"] = from
	for _, n := range []int{0, 129} {
		via["number"] = n
		check(400)
	}
	for _, n := range []int{1, 3} {
		via["number"] = n
		check(409)
	}
	via["number"] = 2
	write("入口", "修改过 [[其他]] [[笔记]]")
	check(409)
	write("入口", "[[其他]] [[笔记]]")
	check(200)
	write("另一份", "---\naliases: [笔记]\n---")
	check(409)
	write("另一份", "---\nzn_id: N8\n---")
	check(409)
	delete(query, "via")
	check(200)
}
