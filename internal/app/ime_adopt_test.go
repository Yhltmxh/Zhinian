package app

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/ime"
)

// 测试按工作台实际线路保留公开行和原版行号或候选凭据，不发送核对用的原文出处。
type draftRow struct {
	ime.Row
	// Origin 只有建议及副本必须填写。
	Origin string `json:"origin,omitzero"`
}

func handRows(rows []ime.Row) []draftRow {
	out := make([]draftRow, len(rows))
	for i, r := range rows {
		out[i].Row = r
	}
	return out
}

func suggestedRow(t *testing.T, v IMECandidate, n int) draftRow {
	t.Helper()
	if len(v.Ticket) < 65 {
		t.Fatal("没有取得可加入草稿的候选")
	}
	return draftRow{Row: ime.Row{ID: "s" + v.Ticket[:32] + fmt.Sprintf("%032x", n), Text: v.Text, Kind: v.Kind, Code: v.Code, Selected: true}, Origin: v.Ticket}
}

func proposeRows(t *testing.T, a *App, ref IMERef, rows []draftRow) (IMEPreview, error) {
	t.Helper()
	ctx := t.Context()
	cmd := IMEPrepare{Decision: imeDecision(t, a), Read: ref.Read, Base: ref.Version}
	r, err := a.PrepareIME(ctx, cmd)
	if err != nil {
		return IMEPreview{}, err
	}
	raw, err := json.Marshal(map[string]any{"rows": rows})
	if err != nil {
		t.Fatal(err)
	}
	return a.PreviewIME(ctx, r.ID, bytes.NewReader(raw))
}

func acceptRows(t *testing.T, a *App, ref IMERef, rows []draftRow) IMESave {
	t.Helper()
	p, err := proposeRows(t, a, ref, rows)
	if err != nil || p.Blocked || len(p.Errors) > 0 || a.ConfirmDelivery(t.Context(), p) != nil {
		t.Fatal("未能确认候选整表", err)
	}
	return IMESave{Grant: p.Grant, Decision: imeDecision(t, a), Keep: p.NeedsKeep()}
}

func commitRows(t *testing.T, a *App, cmd IMESave) IMESaved {
	t.Helper()
	r, err := a.SaveIME(t.Context(), cmd)
	if err != nil {
		t.Fatal("词表未落稳", err)
	}
	again, err := a.SaveIME(t.Context(), cmd)
	if err != nil || again != r {
		t.Fatal("同键重交重复落版", err)
	}
	bad := cmd
	bad.Keep = !bad.Keep
	if _, err := a.SaveIME(t.Context(), bad); !errors.Is(err, ErrConflict) {
		t.Fatal("同键改参未冲突")
	}
	return r
}

func TestIMEAdopt(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	a.imeDemo = true
	q := sampleChoice(f.choose(t), f.base)
	v := preparedReview(t, a, q)
	if v.Items[1].Ticket != "" {
		t.Fatal("冲突短码可直接采用")
	}
	base := openVersion(t, a, f.base)
	rows := append(handRows(base.Rows), suggestedRow(t, v.Items[0], 2))
	if _, err := a.ReviewIME(ctx, reviewCmd(v, 2, "hold", "b")); err != nil {
		t.Fatal(err)
	}
	p, err := proposeRows(t, a, f.base, rows)
	if err != nil || p.Changes == nil || len(p.Changes.Added) != 1 || len(p.Changes.Unchanged) != 1 || p.Changes.Added[0].Text != "重庆银行" || p.Changes.Unchanged[0] != base.Rows[0] || a.ConfirmDelivery(ctx, p) != nil {
		t.Fatal("保存前缺少有效差异", err)
	}
	if h, err := a.ListIME(ctx); err != nil || h.Revision != 1 {
		t.Fatal("草稿提前采用")
	}
	if draft, err := a.IMECandidates(ctx, q); err != nil || draft.Items[0].State != "pending" || draft.Items[1].State != "held" {
		t.Fatal("加入未保存草稿改变决定", err)
	}
	cmd := IMESave{Grant: p.Grant, Decision: imeDecision(t, a)}
	if got := commitRows(t, a, cmd); got.Version != 2 {
		t.Fatal("没有保存为第二版")
	}
	expectEmptyIME(t, f.target)
	second := allowVersion(t, a, 2)
	after := openVersion(t, a, second)
	if len(after.Rows) != 2 || after.Rows[0] != base.Rows[0] || after.Rows[1].Text != "重庆银行" || len(after.Traces) != 1 || after.Traces[0].Row != after.Rows[1].ID || after.Traces[0].ID != v.ID || after.Traces[0].Source != "重庆银行接口联调" || after.Traces[0].Code != "chong qing yin hang" {
		t.Fatal("出处或原手填行身份丢失")
	}
	q.Against = second
	done, err := a.IMECandidates(ctx, q)
	if err != nil || done.Revision != 2 || done.Items[0].State != "adopted" || done.Items[0].Version != 2 || done.Items[0].Ticket != "" || done.Items[1].State != "held" {
		t.Fatal("采用事实不符", err)
	}
	if _, err := a.ReviewIME(ctx, reviewCmd(done, 1, "reject", "d")); !errors.Is(err, ErrConflict) {
		t.Fatal("原决定被覆盖")
	}
	if _, err := a.ReviewIME(ctx, reviewCmd(done, 2, "reject", "e")); err != nil {
		t.Fatal("不能从采用版继续审阅", err)
	}
	if z, err := a.IMECandidates(ctx, q); err != nil || z.Revision != 3 || z.Items[1].State != "rejected" {
		t.Fatal("采用后拒绝决定丢失", err)
	}
}

func TestIMEAdoptionRejects(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	a.imeDemo = true
	q := sampleChoice(f.choose(t), f.base)
	v := preparedReview(t, a, q)
	base := openVersion(t, a, f.base)
	r := suggestedRow(t, v.Items[0], 1)
	for _, bad := range []string{"丢出处", "伪造", "换行号", "换类型", "缺码", "手填冒领"} {
		rows := append(handRows(base.Rows), r)
		switch bad {
		case "丢出处":
			rows[1].Origin = ""
		case "伪造":
			rows[1].Origin += "a"
		case "换行号":
			rows[1].ID = strings.Repeat("8", 32)
		case "换类型":
			rows[1].Kind = "phrase"
			rows[1].Code = "test"
		case "缺码":
			rows[1].Code = ""
		case "手填冒领":
			rows[0].Origin = r.Origin
		}
		if p, err := proposeRows(t, a, f.base, rows); err == nil && len(p.Errors) == 0 && !p.Blocked {
			t.Fatal("危险的候选输入", bad)
		}
	}
	q.Codes = []string{"zhong qing yin hang", "zncs"}
	fixed, err := a.IMECandidates(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	short := suggestedRow(t, fixed.Items[1], 2)
	short.Code = "znpg"
	p, err := proposeRows(t, a, f.base, append(handRows(base.Rows), short))
	if err != nil || !p.Blocked || !p.NeedsKeep() {
		t.Fatal("未提示改回重码", err)
	}
	if _, err := a.SaveIME(ctx, IMESave{Decision: imeDecision(t, a), Grant: p.Grant, Keep: true}); err == nil {
		t.Fatal("借手填保留重码直接采用")
	}
	p, err = proposeRows(t, a, f.base, append(handRows(base.Rows), r))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.ReviewIME(ctx, reviewCmd(v, 1, "reject", "a")); err != nil {
		t.Fatal(err)
	}
	if a.ConfirmDelivery(ctx, p) == nil {
		t.Fatal("拒绝后交付旧预览")
	}
	if _, err := a.SaveIME(ctx, IMESave{Decision: imeDecision(t, a), Grant: p.Grant}); err == nil {
		t.Fatal("拒绝后旧稿生效")
	}
	if _, err := proposeRows(t, a, f.base, append(handRows(base.Rows), r)); err == nil {
		t.Fatal("重放已拒绝的旧选择")
	}
	if h, err := a.ListIME(ctx); err != nil || h.Revision != 1 {
		t.Fatal("发生越权写入")
	}
}

func TestIMEAdoptionSourceChange(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	materials := f.choose(t)
	q := localChoice(materials, f.base)
	v := preparedReview(t, a, q)
	if v.Items[0].Ticket != "" {
		t.Fatal("缺码可直接采用")
	}
	q.Codes = []string{"chong qing yin hang"}
	filled, err := a.IMECandidates(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	rows := append(handRows(openVersion(t, a, f.base).Rows), suggestedRow(t, filled.Items[0], 1))
	revokeIME(t, a, materials.Fields[1].Grant)
	cmd := acceptRows(t, a, f.base, rows)
	if err := os.WriteFile(f.file, []byte(dictionaryNote+"只改正文"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SaveIME(ctx, cmd); err == nil {
		t.Fatal("保存未复核来源")
	}
	if h, err := a.ListIME(ctx); err != nil || h.Revision != 1 {
		t.Fatal("未授权新版")
	}
}

func TestIMEWordDelivery(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	_, rows := chosenTrial(t, f, "sample")
	p, err := proposeRows(t, a, f.base, rows)
	if err != nil {
		t.Fatal(err)
	}
	p.Changes.Added[0].Text = "替换原建议"
	if a.ConfirmDelivery(ctx, p) == nil {
		t.Error("更改整表预览正文仍获交付")
	}
	commitRows(t, a, acceptRows(t, a, f.base, rows))
	two := allowVersion(t, a, 2)
	opened := openVersion(t, a, two)
	diff, err := a.CompareIME(ctx, IMECompare{From: f.base, To: two, Revision: 2})
	if err != nil {
		t.Fatal(err)
	}
	diff.Changes.Added[0].Code = "zhong qing yin hang"
	if a.ConfirmDelivery(ctx, diff) == nil {
		t.Error("改写差异仍获交付")
	}
	preview, _ := exportOffer(t, a, exportQuery(t, a, two, "first", ""))
	preview.Dictionary += "另一份输出"
	if a.ConfirmDelivery(ctx, preview) == nil {
		t.Error("改写导出仍获交付")
	}
	if err := os.WriteFile(f.file, []byte(dictionaryNote+"外改"), 0600); err != nil {
		t.Fatal(err)
	}
	opened.IMERef = f.base
	if a.ConfirmDelivery(ctx, opened) == nil {
		t.Fatal("旧版受限内容借其他版引用交付")
	}
}

func TestIMEWordStrippedOrigin(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	v, rows := chosenTrial(t, f, "sample")
	commitRows(t, a, acceptRows(t, a, f.base, rows))
	two := allowVersion(t, a, 2)
	original := openVersion(t, a, two)
	revokeIME(t, a, v.Selection.Fields[1].Grant)
	for _, from := range []IMERef{{}, f.base} {
		r, err := a.PrepareIME(ctx, IMEPrepare{Decision: imeDecision(t, a), Base: 2, RebuildFrom: from.Version, Read: from.Read, RebuildEmpty: from.Version == 0})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(map[string]any{"rows": original.Rows})
		if err != nil {
			t.Fatal(err)
		}
		if p, err := a.PreviewIME(ctx, r.ID, bytes.NewReader(raw)); err == nil || len(p.Dictionary) > 0 {
			t.Error("重建摘掉已有受限行的出处", from.Version)
		}
	}
	if h, err := a.ListIME(ctx); err != nil || h.Revision != 2 {
		t.Fatal("越权保存")
	}
}

func TestIMEWordNoSelectedCopy(t *testing.T) {
	f := noteFixture(t)
	a := f.a
	_, rows := chosenTrial(t, f, "sample")
	rows[1].Selected = false
	if p, err := proposeRows(t, a, f.base, rows); err == nil && !p.Blocked && len(p.Errors) == 0 {
		t.Error("未选用任何副本仍可采用建议")
	}
}

func TestIMEWordIndex(t *testing.T) {
	f := noteFixture(t)
	a := f.a
	_, rows := chosenTrial(t, f, "sample")
	commitRows(t, a, acceptRows(t, a, f.base, rows))
	b, err := a.imeBook(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	e := b.index.Entries[1]
	if b.status.RecordedIME(e.Store, e.Command.approval(2, e.Record)) {
		t.Fatal("清单领先标记一代时，摘除采用索引仍能核准原命令")
	}
}

func TestIMEWordInheritAfterSave(t *testing.T) {
	f := noteFixture(t)
	a, ctx := f.a, t.Context()
	first := openVersion(t, a, f.base)
	// 同文手填项虽与建议内容相近，始终按自己的旧行号核对。
	saveRows(t, a, f.base, append(first.Rows, ime.Row{ID: strings.Repeat("c", 32), Kind: "word", Text: "重庆银行", Code: "zhong qing yin hang", Selected: true}))
	f.base = allowVersion(t, a, 2)
	hand := openVersion(t, a, f.base).Rows[1]
	v, rows := chosenTrial(t, f, "sample")
	commitRows(t, a, acceptRows(t, a, f.base, rows))
	three := allowVersion(t, a, 3)
	third := openVersion(t, a, three)
	if len(third.Traces) != 1 || third.Rows[1] != hand || third.Traces[0].Row != third.Rows[2].ID {
		t.Fatal("手填项被错当作同文建议")
	}
	next := handRows(third.Rows)
	next[2].Origin = next[2].ID
	copy := next[2]
	copy.ID = "s" + copy.Origin + strings.Repeat("c", 32)
	copy.Text = "重庆"
	copy.Code = "chong qing"
	next[2].Text = "银行"
	next[2].Code = "yin hang"
	next[2].Selected = false
	commitRows(t, a, acceptRows(t, a, three, append(next, copy)))
	four := allowVersion(t, a, 4)
	current := openVersion(t, a, four)
	if current.Rows[1] != hand || current.Rows[2].ID != third.Rows[2].ID || current.Rows[3].ID == current.Rows[2].ID || len(current.Traces) != 2 {
		t.Fatal("已存行身份或副本不符")
	}
	for _, trace := range current.Traces {
		if trace.Text != "重庆银行" || trace.ID != v.ID || trace.Code != "chong qing yin hang" {
			t.Fatal("人工编辑覆盖了原建议")
		}
	}
	revokeIME(t, a, v.Read)
	for _, ref := range []IMERef{three, four} {
		if got, err := a.OpenIME(ctx, ref); err == nil || len(got.Rows)+len(got.Traces) > 0 {
			t.Fatal("撤销结果读权未限制原版及副本")
		}
	}
	if openVersion(t, a, f.base).Rows[1] != hand {
		t.Fatal("同文手填版被误限")
	}
}
