package httpui

import (
	"encoding/json/v2"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/distill"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 结果保存和读取独立授权。命令与回执不携带原建议，未获阅读权时原查询只返回状态。
func authorizeResult(t *testing.T, s *Server, token string, q app.IMECandidateQuery, keys string) app.IMECandidates {
	t.Helper()
	var initial app.IMECandidates
	archiveAPI(t, s, token, "ime/candidates", q, 200, &initial)
	c := app.IMEResultPermit{Decision: basis(t, s, token, keys[:1]), ID: initial.ID, IMEInput: q.IMEInput}
	for _, path := range []string{"ime/save-result", "ime/read-result"} {
		archiveAPI(t, s, "", path, c, 401, nil)
		raw, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{
			strings.Replace(string(raw), "{", `{"answer":"不可回显",`, 1),
			strings.Replace(string(raw), `"expectedRevision":`, `"other":`, 1),
			strings.Replace(string(raw), `"id":"`+initial.ID+`"`, `"id":null`, 1),
		} {
			w := serve(s, request("POST", "/api/"+path, bad, token))
			if w.Code != 400 || strings.Contains(w.Body.String(), "不可回显") {
				t.Fatal("未拒绝未知字段或空值", w.Code)
			}
		}
	}
	archiveAPI(t, s, token, "ime/read-result", c, 403, nil)
	var store, read policy.Receipt
	ack := archiveAPI(t, s, token, "ime/save-result", c, 200, &store)
	if ack != archiveAPI(t, s, token, "ime/save-result", c, 200, nil) || strings.Contains(ack, "重庆") || strings.Contains(ack, "PostgreSQL") {
		t.Fatal("保存回执重交不符")
	}
	var locked app.IMECandidates
	body := archiveAPI(t, s, token, "ime/candidates", q, 200, &locked)
	if locked.Store != store.ID || !locked.Saved || locked.Read != "" || len(locked.Items) != 0 || strings.Contains(body, "PostgreSQL") || strings.Contains(body, "重庆") {
		t.Fatal("保存授权代替了阅读")
	}
	c.Decision = basis(t, s, token, keys[1:])
	archiveAPI(t, s, token, "ime/read-result", c, 200, &read)
	var ready app.IMECandidates
	archiveAPI(t, s, token, "ime/candidates", q, 200, &ready)
	if ready.Store != store.ID || ready.Read != read.ID || !ready.Saved || len(ready.Items) == 0 || ready.Revision != 0 {
		t.Fatal("缺可审阅的原批次")
	}
	return ready
}

func TestIMEReviewHTTP(t *testing.T) {
	s, token, list := wordServer(t)
	selected := wordSelection(t, s, token, list)
	selected.Fields = selected.Fields[1:]
	q := app.IMECandidateQuery{IMEInput: app.IMEInput{Mode: "local", Selection: selected, Pick: &distill.WordPick{Kind: "phrase", Start: 1, End: 10}}, Codes: []string{"zncs"}}
	v := authorizeResult(t, s, token, q, "45")
	if len(v.Items) != 1 || v.Items[0].Ticket == "" {
		t.Fatal("无可加入凭据")
	}
	check := app.IMESourceCheck{Tickets: []string{v.Items[0].Ticket}}
	archiveAPI(t, s, "", "ime/check-sources", check, 401, nil)
	archiveAPI(t, s, token, "ime/check-sources", map[string]any{"tickets": check.Tickets}, 400, nil)
	archiveAPI(t, s, token, "ime/check-sources", map[string]any{"tickets": check.Tickets, "versions": []any{}, "preview": ""}, 400, nil)
	var head policy.Head
	body := archiveAPI(t, s, token, "ime/check-sources", check, 200, &head)
	if head != v.Head || strings.Contains(body, "PostgreSQL") || strings.Contains(body, v.Items[0].Ticket) {
		t.Fatal("复核回传了正文或临时票")
	}
	c := app.IMEReview{IMEInput: q.IMEInput, ID: v.ID, Read: v.Read, Store: v.Store, Item: 1, Revision: 0, Choice: "hold", RequestKey: strings.Repeat("6", 32)}
	const path = "ime/review"
	archiveAPI(t, s, "", path, c, 401, nil)
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(string(raw), `"revision":0,`, "", 1),
		strings.Replace(string(raw), `"revision":0`, `"revision":null`, 1),
		strings.Replace(string(raw), "{", `{"suggestion":"不可回显",`, 1),
		strings.Replace(string(raw), "hold", "adopt", 1),
	} {
		w := serve(s, request("POST", "/api/"+path, bad, token))
		if w.Code != 400 || strings.Contains(w.Body.String(), "不可回显") {
			t.Fatal("审阅接受非法命令", w.Code)
		}
	}
	wrong := c
	wrong.Read = c.Store
	archiveAPI(t, s, token, path, wrong, 403, nil)
	var ack app.IMEReviewed
	saved := archiveAPI(t, s, token, path, c, 200, &ack)
	if ack.Revision != 1 || ack.RequestKey != c.RequestKey || saved != archiveAPI(t, s, token, path, c, 200, nil) || strings.Contains(saved, "PostgreSQL") {
		t.Fatal("双击回执异常")
	}
	c.Choice = "reject"
	archiveAPI(t, s, token, path, c, 409, nil)
	c.RequestKey = strings.Repeat("7", 32)
	archiveAPI(t, s, token, path, c, 409, nil)
	archiveAPI(t, s, token, "ime/check-sources", check, 409, nil)
	c.Revision = 1
	archiveAPI(t, s, token, path, c, 200, nil)
	var after app.IMECandidates
	archiveAPI(t, s, token, "ime/candidates", q, 200, &after)
	if after.Revision != 2 || after.Items[0].State != "rejected" || after.Items[0].Ticket != "" {
		t.Fatal("拒绝后重开仍可采用")
	}
	archiveAPI(t, s, token, "permissions/revoke", app.RevokeCommand{Decision: basis(t, s, token, "8"), Grant: c.Read}, 200, nil)
	if strings.Contains(archiveAPI(t, s, token, "ime/candidates", q, 200, nil), "PostgreSQL") {
		t.Fatal("撤销后返回建议")
	}
	archiveAPI(t, s, token, path, c, 403, nil)
}

func TestIMEPreviewCheckHTTP(t *testing.T) {
	s, token := taskServer(t, t.TempDir())
	grant := imeTicket(t, s, token, "1")
	const path = "ime/check-sources"
	check := app.IMESourceCheck{Preview: grant}
	archiveAPI(t, s, token, path, check, 409, nil)
	if w := serve(s, imeRequest(token, grant, imeForm)); w.Code != 200 {
		t.Fatal("未能预览", w.Code)
	}
	body := archiveAPI(t, s, token, path, check, 200, nil)
	if strings.Contains(body, grant) || strings.Contains(body, "知年") || strings.Contains(body, "zhi nian") {
		t.Fatal("复核结果回传敏感数据")
	}
	for _, preview := range []any{"", nil, 7} {
		archiveAPI(t, s, token, path, map[string]any{"tickets": []string{"fake"}, "versions": []any{}, "preview": preview}, 400, nil)
	}
	archiveAPI(t, s, token, path, check, 200, nil)
	imeTicket(t, s, token, "2")
	archiveAPI(t, s, token, path, check, 409, nil)
}
