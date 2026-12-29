package archive

import (
	"encoding/json/v2"
	"strings"
	"testing"
)

func TestSourceMetadata(t *testing.T) {
	in := exampleInput()
	in.Source, in.Collection = "chatgpt", "set-8"
	base := mustRef(t, in)
	if !strings.Contains(string(markdown(in, base)), "未归类") {
		t.Error("缺少项目时未说明")
	}
	const data = `{"created":"2026-10-05T02:15:00.125Z","projectKey":"p1","projectName":"备份 ![[内容]]"}`
	if err := json.Unmarshal([]byte(data), &in, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal("不能保留来源元数据", err)
	}
	ref := mustRef(t, in)
	body := string(markdown(in, ref))
	if ref.ID != base.ID || ref.Version == base.Version || !strings.Contains(body, "备份") || !strings.Contains(body, "p1") || !strings.Contains(body, "2026-10-05T02:15:00.125Z") || strings.Contains(body, "![[") {
		t.Fatal("项目或时间影响身份、丢失或引入活动内容")
	}
	for _, value := range []string{`{"created":"2026-10-05"}`, `{"projectKey":""}`, `{"projectName":" "}`, `{"projectKey":"p\u0000"}`} {
		bad := in
		if err := json.Unmarshal([]byte(value), &bad); err != nil {
			t.Fatal(err)
		}
		if _, err := Identify(bad); err == nil {
			t.Fatal("接收不完整或矛盾的元数据")
		}
	}
}
