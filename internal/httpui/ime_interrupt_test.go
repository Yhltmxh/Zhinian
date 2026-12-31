package httpui

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

const wordNote = "---\ntitle: 重庆银行接口联调\ntags:\n  - PostgreSQL\n  - 内部样本\n---\n# 正文标题\n\n这段正文和 #正文标记 不参与挑词。\n"
const wordFirst = `{"rows":[{"id":"11111111111111111111111111111111","kind":"phrase","text":"知年评估","code":"znpg","selected":true}]}`

// 测试方保存命令及选材引用，不把配对令牌、原文或答案写入交接文件。
type resumeWord struct {
	// Command 是点保存时原封不动的版本命令。
	Command app.IMESave
	// Input 仅供重开同批审阅。
	Input app.IMEInput
}

// 在响应第一个字节交给请求方之前停住。正常错误不产生就绪信号。
type beforeWordReply struct{ *httptest.ResponseRecorder }

func (w beforeWordReply) WriteHeader(status int) {
	if status == http.StatusOK {
		fmt.Println("ready")
		// 对端正常情况下只会强停本进程。管道提前关闭则立即返回，让本次测试失败。
		_, _ = io.ReadFull(os.Stdin, make([]byte, 1))
	}
	w.ResponseRecorder.WriteHeader(status)
}

func demoWordServer(t *testing.T, base string) (*Server, string) {
	t.Helper()
	d, err := local.OpenWorkspaceWithIME(filepath.Join(base, "data"), filepath.Join(base, "vault"), "", "", filepath.Join(base, "output"))
	if err != nil {
		t.Fatal("打开合成工作区失败", err)
	}
	var code string
	s := New(host, func(v string) error { code = v; return nil })
	s.App = app.NewIMEDemo(d)
	t.Cleanup(func() {
		s.App.Stop()
		if err := d.Close(); err != nil {
			t.Error(err)
		}
	})
	if err = s.PairingCode(); err != nil {
		t.Fatal(err)
	}
	return s, paired(t, s, code)
}

// 在隔离演示实例中改第二条短码。只有按权保存成功才会在写回执前通知父进程。
func saveBeforeWordKill(t *testing.T, offline bool) {
	base, err := os.Getwd()
	if err != nil || !strings.HasPrefix(filepath.Base(base), "ime-1a-interrupt-") {
		t.Fatal("未使用临时工作区")
	}
	for _, dir := range []string{"vault", "output"} {
		if err = os.Mkdir(filepath.Join(base, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.WriteFile(filepath.Join(base, "vault", "合成编号.md"), []byte(wordNote), 0600); err != nil {
		t.Fatal(err)
	}
	s, token := demoWordServer(t, base)
	first := imeSaveRead(t, s, token, app.IMERef{}, "456", wordFirst)
	var places app.Locations
	archiveAPI(t, s, token, "directories", nil, 200, &places)
	var grant policy.Receipt
	archiveAPI(t, s, token, "permissions/directory", app.DirectoryCommand{Decision: basis(t, s, token, "1"), Kind: "vault", ID: places.Vault.ID}, 200, &grant)
	material := wordSelection(t, s, token, app.IMENoteList{ID: places.Vault.ID, Read: grant.ID})
	q := app.IMECandidateQuery{IMEInput: app.IMEInput{Mode: "sample", Selection: material}, Against: first}
	if offline {
		cmd := offlineRequest(t, s, token, material)
		var j app.ModelJob
		archiveAPI(t, s, token, "ime/model-jobs", cmd, 202, &j)
		startOfflineWorker(t, s)
		waitOffline(t, s, j.ID)
		q.Mode, q.Task = "offline", j.ID
	}
	v := authorizeResult(t, s, token, q, "78")
	if len(v.Items) != 2 || v.Items[1].Ticket != "" || v.Items[1].Original != "znpg" {
		t.Fatal("未先拦截重码")
	}
	q.Codes = []string{"chong qing yin hang", "zncs"}
	var corrected app.IMECandidates
	archiveAPI(t, s, token, "ime/candidates", q, 200, &corrected)
	c := corrected.Items[1]
	if len(c.Ticket) < 64 || c.Code != "zncs" || c.Original != "znpg" {
		t.Fatal("未保留原建议")
	}
	var old app.IMEOpened
	archiveAPI(t, s, token, "ime/open", first, 200, &old)
	row := map[string]any{"id": "s" + c.Ticket[:32] + strings.Repeat("9", 32), "kind": c.Kind, "text": c.Text, "code": c.Code, "selected": true, "origin": c.Ticket}
	raw, err := json.Marshal(map[string]any{"rows": []any{old.Rows[0], row}})
	if err != nil {
		t.Fatal(err)
	}
	archiveAPI(t, s, token, "ime/prepare", app.IMEPrepare{Decision: basis(t, s, token, "9"), Base: 1, Read: first.Read}, 200, &grant)
	res := serve(s, imeRequest(token, grant.ID, string(raw)))
	var preview app.IMEPreview
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &preview) != nil || preview.Changes == nil || len(preview.Changes.Added) != 1 || preview.Changes.Added[0].Code != "zncs" || preview.Blocked {
		t.Fatal("改码后的整表核对失败")
	}
	pending := resumeWord{Command: app.IMESave{Decision: basis(t, s, token, "a"), Grant: grant.ID}, Input: q.IMEInput}
	info, err := json.Marshal(pending)
	if err != nil || os.WriteFile(filepath.Join(base, "retry.json"), info, 0600) != nil {
		t.Fatal("无法交接原命令")
	}
	cmd, err := json.Marshal(pending.Command)
	if err != nil {
		t.Fatal(err)
	}
	s.ServeHTTP(beforeWordReply{httptest.NewRecorder()}, request("POST", "/api/ime/save", string(cmd), token))
	t.Fatal("未能在正常响应前强停")
}

func stopWordChild(t *testing.T, base, cache string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	// 各个顶层用例只从本用例进入子进程，不能由一个场景替另一个触发就绪信号。
	cmd := exec.CommandContext(ctx, exe, "-test.run=^"+t.Name()+"$")
	cmd.Dir = base
	cmd.Env = []string{"ZHINIAN_WORD_STOP=1"}
	for _, key := range []string{"TEMP", "TMP", "TMPDIR", "USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA"} {
		cmd.Env = append(cmd.Env, key+"="+cache)
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	// 进程退出后不再写入，关闭管道只释放句柄。
	defer input.Close()
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		// 若断言失败，只回收本次子进程。清理错误不能替代先前的失败。
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	scanner := bufio.NewScanner(output)
	if !scanner.Scan() || scanner.Text() != "ready" {
		t.Fatal("未到达本次提交后且回执前")
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err = cmd.Wait(); !errors.As(err, &exit) || exit.Success() || ctx.Err() != nil {
		t.Fatal("未真正强停本次进程")
	}
}

func TestIMEWordHardStop(t *testing.T) { verifyWordStop(t, false) }

func TestOfflineWordHardStop(t *testing.T) { verifyWordStop(t, true) }

func verifyWordStop(t *testing.T, offline bool) {
	if os.Getenv("ZHINIAN_WORD_STOP") == "1" {
		saveBeforeWordKill(t, offline)
		return
	}
	base, err := os.MkdirTemp(t.TempDir(), "ime-1a-interrupt-")
	if err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	t.Setenv("LOCALAPPDATA", cache)
	stopWordChild(t, base, cache)
	info, err := os.ReadFile(filepath.Join(base, "retry.json"))
	var r resumeWord
	if err != nil || json.Unmarshal(info, &r, json.RejectUnknownMembers(true)) != nil {
		t.Fatal("原命令不可用")
	}
	s, token := demoWordServer(t, base)
	var h app.IMEHistory
	before := archiveAPI(t, s, token, "ime/history", nil, 200, &h)
	if h.Revision != 2 || len(h.Versions) != 2 || h.Versions[0].Read != "" || h.Head.Revision != r.Command.ExpectedRevision+1 {
		t.Fatal("强停后没有准确恢复已提交版本")
	}
	var saved app.IMESaved
	ack := archiveAPI(t, s, token, "ime/save", r.Command, 200, &saved)
	if saved.Version != 2 || saved.Grant == "" || ack != archiveAPI(t, s, token, "ime/save", r.Command, 200, nil) || before != archiveAPI(t, s, token, "ime/history", nil, 200, nil) {
		t.Fatal("重交又增加了版本或许可")
	}
	bad := r.Command
	bad.Keep = true
	archiveAPI(t, s, token, "ime/save", bad, 409, nil)
	var grant policy.Receipt
	archiveAPI(t, s, token, "ime/read", app.IMERead{Decision: basis(t, s, token, "b"), Version: 2}, 200, &grant)
	ref := app.IMERef{Version: 2, Read: grant.ID}
	var opened app.IMEOpened
	archiveAPI(t, s, token, "ime/open", ref, 200, &opened)
	if len(opened.Rows) != 2 || opened.Rows[0].Code != "znpg" || opened.Rows[1].Code != "zncs" || opened.Rows[1].Text != "PostgreSQL" || len(opened.Traces) != 1 || opened.Traces[0].Code != "znpg" || opened.Traces[0].Item != 2 {
		t.Fatal("原短语、修订或建议出处错误")
	}
	var review app.IMECandidates
	archiveAPI(t, s, token, "ime/candidates", app.IMECandidateQuery{IMEInput: r.Input, Against: ref}, 200, &review)
	if review.Revision != 1 || len(review.Items) != 2 || review.Items[1].State != "adopted" || review.Items[1].Version != 2 || review.Items[1].Ticket != "" || review.Items[0].State != "pending" {
		t.Fatal("丢失回执后未恢复唯一采用决定")
	}
	if offline {
		if r.Input.Mode != "offline" || r.Input.Task == "" {
			t.Fatal("重启丢失离线签收号")
		}
		waitOffline(t, s, r.Input.Task)
		var panel app.ModelJobs
		archiveAPI(t, s, token, "ime/model-jobs", nil, 200, &panel)
		if panel.Usage.All.Total.Known != "150" || panel.Usage.All.Count != 1 {
			t.Fatal("恢复改码后重复调用")
		}
	}
	if files, err := os.ReadDir(filepath.Join(base, "output")); err != nil || len(files) > 0 {
		t.Fatal("保存误触发导出")
	}
	if b, err := os.ReadFile(filepath.Join(base, "vault", "合成编号.md")); err != nil || string(b) != wordNote {
		t.Fatal("原笔记被修改")
	}
}
