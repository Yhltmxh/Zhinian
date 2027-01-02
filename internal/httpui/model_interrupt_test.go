package httpui

import (
	"encoding/json/v2"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 只在父测试的临时工作区重现批准已落盘、浏览器一个字节也没收到的交接点。
func approveBeforeKill(t *testing.T) {
	t.Helper()
	base, err := os.Getwd()
	if err != nil || !strings.HasPrefix(filepath.Base(base), "model-1b-interrupt-") {
		t.Fatal("未使用合成工作区")
	}
	s, token := demoWordServer(t, base)
	var locations app.Locations
	archiveAPI(t, s, token, "directories", nil, 200, &locations)
	var granted policy.Receipt
	archiveAPI(t, s, token, "permissions/directory", app.DirectoryCommand{Decision: basis(t, s, token, "1"), Kind: "vault", ID: locations.Vault.ID}, 200, &granted)
	q := wordSelection(t, s, token, app.IMENoteList{ID: locations.Vault.ID, Read: granted.ID})
	archiveAPI(t, s, token, "settings/models", modelCommand(), 200, nil)
	c := modelApproval(t, s, token, q)
	// 测试方仅保留命令引用，不将会话、模型凭据、原文或预览写入文件。
	raw, err := json.Marshal(c)
	if err != nil || os.WriteFile(filepath.Join(base, "decision.json"), raw, 0600) != nil {
		t.Fatal("无法保留原决定")
	}
	s.ServeHTTP(beforeWordReply{httptest.NewRecorder()}, request("POST", "/api/ime/model-approve", string(raw), token))
	t.Fatal("未在响应前停止")
}

func TestModelApprovalHardStop(t *testing.T) {
	if os.Getenv("ZHINIAN_WORD_STOP") == "1" {
		approveBeforeKill(t)
		return
	}
	base, err := os.MkdirTemp(t.TempDir(), "model-1b-interrupt-")
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"vault", "output"} {
		if err := os.Mkdir(filepath.Join(base, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(base, "vault", "合成编号.md")
	if err := os.WriteFile(file, []byte(wordNote), 0600); err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	t.Setenv("LOCALAPPDATA", cache)
	stopWordChild(t, base, cache)
	raw, err := os.ReadFile(filepath.Join(base, "decision.json"))
	var c app.ModelApproval
	if err != nil || json.Unmarshal(raw, &c, json.RejectUnknownMembers(true)) != nil {
		t.Fatal("无法核对决定")
	}
	s, token := demoWordServer(t, base)
	var v app.ModelPreview
	archiveAPI(t, s, token, "ime/model-preview", c.Selection, 200, &v)
	if v.Recorded == "" || v.Approved != "" || v.Scope != c.Scope || v.Head.Revision != c.ExpectedRevision+1 || v.Ticket.Seal == c.Ticket.Seal {
		t.Fatal("重启后未能重新核对唯一决定")
	}
	var ack policy.Receipt
	for range 2 {
		archiveAPI(t, s, token, "ime/model-approve", c, 200, &ack)
		if ack.ID != v.Recorded || ack.Current != v.Head.Revision || ack.Revoked {
			t.Fatal("重交原决定产生了额外变更")
		}
	}
	archiveAPI(t, s, token, "permissions/revoke", app.RevokeCommand{Decision: basis(t, s, token, "5"), Grant: ack.ID}, 200, nil)
	archiveAPI(t, s, token, "ime/model-approve", c, 200, &ack)
	if !ack.Revoked || ack.Current != v.Head.Revision+1 {
		t.Fatal("撤权后重交恢复了模拟批准")
	}
	if body, err := os.ReadFile(file); err != nil || string(body) != wordNote {
		t.Fatal("强停恢复改动了主库")
	}
	if rows, err := os.ReadDir(filepath.Join(base, "output")); err != nil || len(rows) > 0 {
		t.Fatal("模拟批准写入了导出目录")
	}
}
