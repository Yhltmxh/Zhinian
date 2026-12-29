package app

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
)

func TestUploadImportResume(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := t.TempDir()
	var id string
	var command ImportCommand
	skipped := strings.NewReplacer("e1", "e2", "甲", "未选乙").Replace(exported)
	t.Run("按所选签收", func(t *testing.T) {
		a := openApp(t, root)
		defer closeApp(t, a)
		defer a.Stop()
		ticket := uploadTicket(t, a, "1", 2)
		p, err := a.InspectUpload(t.Context(), ticket, strings.NewReader("["+skipped+","+exported+"]"))
		if err != nil || len(p.Options) != 2 {
			t.Fatal(err)
		}
		command = selectionCommand(t, a, p, "2", 1)
		j := admit(t, a, command)
		id = j.ID
		if _, err := a.UploadPreview(t.Context(), ticket); !errors.Is(err, ErrExpired) {
			t.Fatal("签收后仍保留待选原文")
		}
	})
	synctest.Test(t, func(t *testing.T) {
		a := openApp(t, root)
		defer closeApp(t, a)
		stop := runWorker(t, a)
		defer stop()
		j := jobNow(t, a, id, "completed")
		if j.Items[0].Outcome != "done" {
			t.Fatal("后台未能从原选择完成归档", j.Items)
		}
		again, err := a.SubmitImport(t.Context(), command)
		if err != nil || again.ID != id {
			t.Fatal("重启后换了签收任务")
		}
		list, err := a.Archives(t.Context())
		if err != nil || len(list.Rows) != 1 || list.Rows[0].State != "locked" {
			t.Fatal("已保存不表示可阅读")
		}
		key := list.Rows[0].ID
		if _, err := a.AllowRead(t.Context(), ReadCommand{Decision: decide(t, a, "3"), Selected: []string{key}}); err != nil {
			t.Fatal(err)
		}
		detail, err := a.Original(t.Context(), key)
		if err != nil || detail.Input.Key != "e1" || detail.Input.ProjectName != "演练" || detail.Input.Location != "条目 1 · 会话 2" || detail.Input.Messages[0].Text != "甲的原话" || !strings.HasPrefix(detail.Path, "chatgpt/") {
			t.Fatal("原始位置、角色或项目不可追溯", err)
		}
		p, err := a.InspectUpload(t.Context(), uploadTicket(t, a, "4", 2), strings.NewReader(exported))
		b, _ := json.Marshal(p)
		if err != nil || len(p.Options) != 1 || !bytes.Contains(b, []byte(`"known":true`)) {
			t.Fatal("相同集合重导未在预检时提示已归档")
		}
		second := admit(t, a, selectionCommand(t, a, p, "5", 0))
		if now := jobNow(t, a, second.ID, "completed"); now.Items[0].Outcome != "reused" {
			t.Fatal("重导未复用")
		}
		other, err := a.InspectUpload(t.Context(), uploadTicket(t, a, "6", 3), strings.NewReader(exported))
		b, _ = json.Marshal(other)
		if err != nil || bytes.Contains(b, []byte(`"known":true`)) || len(other.Options) != 1 || other.Options[0].ID == p.Options[0].ID {
			t.Fatal("跨集合误判重复")
		}
	})
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Contains(body, []byte("未选乙")) {
			t.Fatal("未选标题或原话进入永久记录")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestOversizeBeforeStore(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	defer a.Stop()
	ticket := uploadTicket(t, a, "1", 1)
	first := strings.Replace(exported, "甲的原话", strings.Repeat("a", 1800<<10), 1)
	p, err := a.InspectUpload(t.Context(), ticket, strings.NewReader("["+first+","+strings.Replace(first, "e1", "e2", 1)+","+strings.Replace(first, "e1", "e3", 1)+"]"))
	if err != nil || len(p.Options) != 3 || p.Limit != 5<<20 || p.Options[0].Bytes < 1800<<10 || p.Options[0].Known {
		t.Fatal("超出整批签收量前无法选择", err)
	}
	if _, err := a.SubmitImport(t.Context(), selectionCommand(t, a, p, "2", 0, 1, 2)); !errors.Is(err, ErrUploadLimit) {
		t.Fatal("未预留后续进度空间", err)
	}
	if s, err := a.Permissions(); err != nil || s.Head.Revision != 1 || len(s.Grants) != 1 || s.Grants[0].Action != "collect" {
		t.Fatal("超限仍留下保存许可", err)
	}
	admit(t, a, selectionCommand(t, a, p, "3", 2))
}

func TestUnkeyedCopiesRequireMatching(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	root := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		a := openApp(t, root)
		defer closeApp(t, a)
		defer runWorker(t, a)()
		ctx := t.Context()
		noKey := strings.Replace(exported, `"conversation_id":"e1",`, "", 1)
		other := strings.Replace(noKey, "甲的原话", "修改后不能自动关联", 1)
		inspect := func(key string, items ...string) Preview {
			t.Helper()
			p, err := a.InspectUpload(ctx, uploadTicket(t, a, key, 7), strings.NewReader("["+strings.Join(items, ",")+"]"))
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
		solo := inspect("1", noKey)
		if len(solo.Options) != 1 {
			t.Fatal("单份完整快照不可选")
		}
		r := admit(t, a, selectionCommand(t, a, solo, "2", 0))
		jobNow(t, a, r.ID, "completed")
		c, err := a.Archives(ctx)
		if err != nil || len(c.Rows) != 1 {
			t.Fatal("未归档单一快照", err)
		}
		id := c.Rows[0].ID
		if _, err := a.AllowRead(ctx, ReadCommand{Decision: decide(t, a, "3"), Selected: []string{id}}); err != nil {
			t.Fatal(err)
		}
		detail, err := a.Original(ctx, id)
		if err != nil || detail.Input.Key != "" || detail.Relation != "initial" || detail.Input.Messages[0].Text != "甲的原话" {
			t.Fatal("给无键快照补造了身份", err)
		}
		mixed := inspect("4", noKey, exported, noKey, other, noKey, exported)
		body, err := json.Marshal(mixed)
		if err != nil || len(mixed.Options) != 2 || !bytes.Contains(body, []byte(`"ambiguous":3`)) || mixed.Duplicates != 1 || mixed.Options[0].Known || mixed.Options[1].Known || bytes.Count(body, []byte(`"snapshot":true`)) != 1 {
			t.Fatal("同批有歧义的原件被选中或误认为普通副本")
		}
		bad := selectionCommand(t, a, mixed, "5", 0)
		bad.Selected[0] = solo.Options[0].ID
		if _, err := a.SubmitImport(ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Fatal("提交了待匹配的副本", err)
		}
		again := inspect("6", other, noKey)
		if len(again.Options) != 2 || again.Options[0].Known || !again.Options[1].Known || again.Options[1].ID != solo.Options[0].ID {
			t.Fatal("不能在位置变化后精确识别快照")
		}
		j := admit(t, a, selectionCommand(t, a, again, "7", 0, 1))
		after := jobNow(t, a, j.ID, "completed")
		if after.Items[0].Outcome != "done" || after.Items[1].Outcome != "reused" {
			t.Fatal("误合并缺键的会话")
		}
	})
}
