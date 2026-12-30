package app

import (
	"encoding/json/v2"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
)

// 捕获同一会话的追加、修订和回导。改标题、换任务、选错同名项都不能代替版本定位。
func TestCatalogKeepsVersionsSeparate(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		a := openApp(t, root)
		defer closeApp(t, a)
		defer runWorker(t, a)()
		list := func() map[string]ArchiveRow {
			t.Helper()
			c, err := a.Archives(ctx)
			if err != nil || c.Isolated != 0 {
				t.Fatal("无法核对版本清单", err)
			}
			rows := map[string]ArchiveRow{}
			for _, row := range c.Rows {
				rows[row.JobID] = row
			}
			return rows
		}
		save := func(body, keys, outcome string) ArchiveRow {
			t.Helper()
			pr, err := a.InspectUpload(ctx, uploadTicket(t, a, keys[:1], 1), strings.NewReader(body))
			if err != nil || len(pr.Options) != 1 || pr.Options[0].Known != (outcome == "reused") {
				t.Fatal("导出版本判重错误", err)
			}
			job := admit(t, a, selectionCommand(t, a, pr, keys[1:], 0))
			if j := jobNow(t, a, job.ID, "completed"); j.Items[0].Outcome != outcome {
				t.Fatal("本项结果不符")
			}
			return list()[job.ID]
		}
		allow := func(row ArchiveRow, key string) string {
			t.Helper()
			b, err := json.Marshal(row)
			if err != nil || row.State != "locked" || strings.Contains(string(b), "ref") || strings.Contains(string(b), "relation") || strings.Contains(string(b), "comparedTo") {
				t.Fatal("未经许可返回版本关系")
			}
			got, err := a.AllowRead(ctx, ReadCommand{Decision: decide(t, a, key), Selected: []string{row.ID}})
			if err != nil {
				t.Fatal(err)
			}
			return got.ID
		}
		read := func(row ArchiveRow, relation, compared string) ArchiveDetail {
			t.Helper()
			current := list()[row.JobID]
			d, err := a.Original(ctx, row.ID)
			if err != nil || current.State != "available" || current.Ref == nil || *current.Ref != d.Ref || current.Relation != relation || current.ComparedTo != compared ||
				d.Relation != relation || len(d.Marks) != len(d.Input.Messages) || len(d.Marks) != current.Messages {
				t.Fatal("清单与详情的原话、关系或定位不一致", err)
			}
			return d
		}
		first := save(exported, "12", "done")
		firstGrant := allow(first, "3")
		d1 := read(first, "initial", "")
		if d1.Marks[0].Change != "original" || !digestID.MatchString(d1.Marks[0].Version) {
			t.Fatal("首版缺消息版本")
		}
		more := strings.NewReplacer(`"children":[]`, `"children":["b"]`, `}},"current_node":"a"`, `},"b":{"id":"b","parent":"a","children":[],"message":{"id":"n","author":{"role":"assistant"},"content":{"content_type":"text","parts":["合成回答一"]}}}},"current_node":"b"`).Replace(exported)
		second := save(more, "45", "done")
		allow(second, "6")
		d2 := read(second, "append", first.ID)
		if d2.Ref.ID != d1.Ref.ID || d2.Ref.Version == d1.Ref.Version || d2.Path == d1.Path || len(d2.Marks) != 2 ||
			d2.Marks[0].Version != d1.Marks[0].Version || d2.Marks[0].Change != "same" || d2.Marks[1].Change != "added" {
			t.Fatal("追加版未复用首条原话")
		}
		third := save(strings.Replace(more, "合成回答一", "合成回答二", 1), "78", "done")
		allow(third, "9")
		d3 := read(third, "parallel", second.ID)
		if d3.Marks[1].Change != "revised" || d3.Marks[1].Version == d2.Marks[1].Version || d3.Input.Messages[1].Text != "合成回答二" {
			t.Fatal("修订覆盖了原回答")
		}
		save(exported, "ab", "reused")
		other := save(strings.Replace(exported, "e1", "e2", 1), "cd", "done")
		allow(other, "e")
		if read(other, "initial", "").Ref.ID == d1.Ref.ID || len(list()) != 4 {
			t.Fatal("同名会话混合或重导产生副本")
		}
		if _, err := a.Revoke(ctx, RevokeCommand{Decision: decide(t, a, "f"), Grant: firstGrant}); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Original(ctx, first.ID); !errors.Is(err, ErrDenied) {
			t.Fatal("凭追加版本读到已撤销的首版")
		}
		d2 = read(second, "append", "")
		data, err := json.Marshal(d2)
		if err != nil || strings.Contains(string(data), d1.Ref.Version) || strings.Contains(string(data), first.ID) || d2.Input.Messages[1].Text != "合成回答一" {
			t.Fatal("暴露已撤权的旧版定位或丢失获准版本内的原话")
		}
	})
}
