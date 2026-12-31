package httpui

import (
	"encoding/json/v2"
	"github.com/Yhltmxh/Zhinian/internal/app"
	"github.com/Yhltmxh/Zhinian/internal/distill"
	"github.com/Yhltmxh/Zhinian/internal/policy"
	"strings"
	"testing"
)

func wordSelection(t *testing.T, s *Server, token string, list app.IMENoteList) app.IMEMaterials {
	t.Helper()
	var names app.IMENotes
	archiveAPI(t, s, token, "ime/notes", list, 200, &names)
	q := app.IMEMaterials{IMENote: app.IMENote{Read: list.Read, Note: names.Items[0].ID}}
	var fields app.IMEFields
	archiveAPI(t, s, token, "ime/fields", q.IMENote, 200, &fields)
	for i, f := range fields.Fields[:2] {
		var r policy.Receipt
		archiveAPI(t, s, token, "ime/allow-field", app.IMEFieldPermit{IMENote: q.IMENote, Field: f.ID, Decision: basis(t, s, token, []string{"2", "3"}[i])}, 200, &r)
		q.Fields = append(q.Fields, app.IMEFieldRef{ID: f.ID, Grant: r.ID})
	}
	return q
}

func TestIMECandidatesHTTP(t *testing.T) {
	s, token, list := wordServer(t)
	selection := wordSelection(t, s, token, list)
	q := app.IMECandidateQuery{IMEInput: app.IMEInput{Mode: "sample", Selection: selection}}
	const path = "ime/candidates"
	archiveAPI(t, s, "", path, q, 401, nil)
	archiveAPI(t, s, token, path, q, 403, nil)
	q.Mode = "local"
	q.Pick = &distill.WordPick{Kind: "phrase", Start: 1, End: 10}
	q.Selection.Fields = q.Selection.Fields[1:]
	var v app.IMECandidates
	body := archiveAPI(t, s, token, path, q, 200, &v)
	if !strings.Contains(body, q.Selection.Fields[0].ID) || !strings.Contains(body, q.Selection.Note) || !strings.Contains(body, `"pick":`) {
		t.Error("本次选择没有绑定到响应")
	}
	if len(v.Items) != 1 || v.Items[0].Source != "PostgreSQL" || v.Items[0].Text != "PostgreSQL" || v.Items[0].Code != "" || v.Mode != "local" || strings.Contains(body, "重庆") || strings.Contains(body, "内部样本") || strings.Contains(body, "正文") {
		t.Fatal("本地标签挑选越界")
	}
	q.Codes = []string{"zncs"}
	archiveAPI(t, s, token, path, q, 200, &v)
	if v.Items[0].Code != "zncs" || v.Items[0].Original != "" {
		t.Fatal("补码不应改变原建议")
	}
	q.Codes = []string{"_bad"}
	archiveAPI(t, s, token, path, q, 400, nil)
	q.Codes = nil
	bytes, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(string(bytes), "{", "{\"answer\":\"不可回传\",", 1),
		strings.Replace(string(bytes), "{", "{\"codes\":[null],", 1),
		strings.Replace(string(bytes), `"start":1`, `"start":0`, 1),
		strings.Replace(string(bytes), `"end":10`, `"end":8`, 1),
		strings.Replace(string(bytes), `"version":0,`, ``, 1),
		strings.Replace(string(bytes), `"against":{"version":0,"read":""}`, `"other":{}`, 1),
	} {
		w := serve(s, request("POST", "/api/"+path, bad, token))
		if w.Code != 400 || strings.Contains(w.Body.String(), "不可回传") {
			t.Fatal("接受伪造或模糊输入", w.Code)
		}
	}
	revokeOnCheck(t, s, token, q.Selection.Fields[0].Grant, 4)
	if body := archiveAPI(t, s, token, path, q, 403, nil); strings.Contains(body, "PostgreSQL") {
		t.Fatal("迟到的候选泄露标签")
	}
}
