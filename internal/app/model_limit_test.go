package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/model"
)

func TestOfflineLimitPausesSameService(t *testing.T) {
	f, q, _ := setupModelPreview(t)
	a, ctx := f.a, t.Context()
	a.imeDemo = true
	for _, name := range []string{"第二.md", "第三.md"} {
		if err := os.WriteFile(filepath.Join(filepath.Dir(f.file), name), []byte(dictionaryNote), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dirs, err := a.Directories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	list, err := a.ListIMENotes(ctx, IMENoteList{ID: dirs.Vault.ID, Read: q.Read})
	if err != nil {
		t.Fatal(err)
	}
	choices := map[string]IMEMaterials{}
	for _, item := range list.Items {
		if item.Path != "第二.md" && item.Path != "第三.md" {
			continue
		}
		next := f
		next.note.Note = item.ID
		choices[item.Path] = next.choose(t)
	}
	first := submitted(t, a, offlineDecision(t, a, q))
	second := submitted(t, a, offlineDecision(t, a, choices["第二.md"]))
	change := modelChange()
	change.RequestKey = secondKey
	change.ExpectedRevision = 1
	change.Profiles.Global.Endpoint = "https://other.example.invalid/v1/chat/completions"
	change.Profiles.Global.Provider = "平台乙"
	change.Profiles.Global.Name = "model-b"
	if _, err = a.SetModelSettings(ctx, change); err != nil {
		t.Fatal(err)
	}
	third := submitted(t, a, offlineDecision(t, a, choices["第三.md"]))
	var counts [2]int
	a.transfer = func(r model.Recipient, _ string, _ func(string) error) func(context.Context) model.Reply {
		if r.Profile.Name == "model-b" {
			counts[1]++
			return func(context.Context) model.Reply { return model.Reply{Finish: "stop", Content: exampleAnswer} }
		}
		counts[0]++
		return func(context.Context) model.Reply { return model.Reply{Finish: "limit", Usage: `{"total_tokens":0}`} }
	}
	// 甲已返回限流。如尝试目录缺失，另篇笔记不能凭旧批准绕过暂停，乙仍独立办理。
	record, err := a.readModel(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.processModel(ctx, record); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(f.data, "private", "attempts", jobsPanel(t, a).Usage.Tasks[0].Attempt)
	away := filepath.Join(f.data, "isolated")
	if err = os.Rename(original, away); err != nil {
		t.Fatal(err)
	}
	if err = a.runModels(ctx); err != nil {
		t.Fatal(err)
	}
	if counts != [2]int{1, 1} {
		t.Fatal("甲的限流缺口应只阻止同服务派发", counts)
	}
	if err = os.Rename(away, original); err != nil {
		t.Fatal(err)
	}
	if err := a.runModels(ctx); err != nil {
		t.Fatal(err)
	}
	panel := jobsPanel(t, a)
	states := map[string]string{}
	for _, j := range panel.Jobs {
		states[j.ID] = j.State
	}
	if counts != [2]int{1, 1} || states[first.ID] != "limited" || states[second.ID] != "paused" || states[third.ID] != "waiting_review" || panel.Usage.All.Count != 2 {
		t.Fatal("限流后未暂停同服务，或阻塞独立服务", counts, states[first.ID], states[second.ID], states[third.ID])
	}
	// 换回甲先核对本次限制。必须另批一次，且仅在取得完整应答后解除同服务暂停。
	change = modelChange()
	change.ExpectedRevision = 2
	change.RequestKey = "abcdabcdabcdabcdabcdabcdabcdabcd"
	if _, err = a.SetModelSettings(ctx, change); err != nil {
		t.Fatal(err)
	}
	retry := offlineDecision(t, a, choices["第二.md"])
	if retry.Retry == "" {
		t.Fatal("甲恢复前未要求用户另批")
	}
	a.transfer = model.Fixed(exampleAnswer)
	renewed := submitted(t, a, retry)
	parallel := submitted(t, a, offlineDecision(t, a, choices["第三.md"]))
	if err = a.runModels(ctx); err != nil {
		t.Fatal(err)
	}
	if v, err := a.ModelCandidates(ctx, ModelReview{Job: renewed.ID, Against: f.base}); err != nil || len(v.Items) != 2 {
		t.Fatal("甲恢复后不能另批", err)
	}
	if v, err := a.ModelCandidates(ctx, ModelReview{Job: parallel.ID, Against: f.base}); err != nil || len(v.Items) != 2 {
		t.Error("另一个已经核对相同限流的任务不应再次暂停", err)
	}
	if c := offlineDecision(t, a, choices["第三.md"]); c.Retry != "" {
		t.Fatal("恢复后无关材料仍被旧限流阻断")
	}
}
