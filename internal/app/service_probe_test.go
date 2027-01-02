package app

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/model"
)

// 检查只取设置和凭据状态，不得因此建立会话、批准派发或回显合成凭据。
func TestServiceProbeCheck(t *testing.T) {
	ctx := t.Context()
	localOnly := openApp(t, t.TempDir())
	defer closeApp(t, localOnly)
	if _, err := localOnly.PreviewServiceProbe(ctx); err == nil {
		t.Fatal("离线实例提供了实连入口")
	}
	a, count := liveApp(t, t.TempDir(), "OK", nil)
	defer closeApp(t, a)
	defer a.Stop()
	if _, err := a.PreviewServiceProbe(ctx); err == nil {
		t.Fatal("未配置也能开始测试")
	}
	enableService(t, a)
	start, err := a.policy.Head()
	if err != nil {
		t.Fatal(err)
	}
	view, err := a.PreviewServiceProbe(ctx)
	if err != nil || view.Profile != deepChange().Profiles.Global || !digestID.MatchString(view.Review) {
		t.Fatal("无法核对已保存的全局服务", err)
	}
	if len(view.Messages) != 2 || view.Messages[0].Role != "system" || view.Messages[0].Content == "" ||
		view.Messages[1].Role != "user" || view.Messages[1].Content != "请只回复 OK。" {
		t.Fatal("未展示普通问答的系统指令与固定问题")
	}
	ensureOmitted(t, view, "ZHINIAN-OFFLINE-", "Bearer", "keyVersion")
	again, err := a.PreviewServiceProbe(ctx)
	if err != nil || again.Review != view.Review {
		t.Fatal("未改配置却无法复查", err)
	}
	end, err := a.policy.Head()
	if err != nil || start != end {
		t.Fatal("检查改变了授权")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := a.PreviewServiceProbe(cancelled); err == nil {
		t.Fatal("已取消仍能核对")
	}
	c := deepChange()
	c.RequestKey, c.ExpectedRevision = strings.Repeat("7", 32), 1
	c.Profiles.Dictionary = nil
	c.Profiles.Global.Account = "另一个合成账号"
	if _, err = a.SetModelSettings(ctx, c); err != nil {
		t.Fatal(err)
	}
	if _, err = a.PreviewServiceProbe(ctx); err == nil {
		t.Fatal("换账号后借用了原来的凭据")
	}
	count(0)
}

// 从独立实例复用已保存的配置。只在本机 TLS 替身核对一次接管、实际消息和用量。
func TestServiceProbeOnce(t *testing.T) {
	ctx := t.Context()
	a, count := liveApp(t, t.TempDir(), " OK ", []string{"请只回复 OK。"})
	defer closeApp(t, a)
	defer a.Stop()
	enableService(t, a)
	view, err := a.PreviewServiceProbe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b := NewDeepSeek(a.data, a.service)
	defer b.Stop()
	for _, review := range []string{"", strings.Repeat("a", 64)} {
		if _, err := b.RunServiceProbe(ctx, review); err == nil {
			t.Fatal("未核对就试调")
		}
	}
	list, err := b.ListChats(ctx)
	if err != nil || len(list.Sessions) != 0 {
		t.Fatal("拒绝时创建了会话")
	}
	count(0)
	result, err := b.RunServiceProbe(ctx, view.Review)
	if err != nil || !result.Matched || result.Usage.Count != 1 || result.Usage.Total.Known != "120" {
		t.Fatal("未能按原尝试核对一次回答", err)
	}
	ensureOmitted(t, result, "ZHINIAN-OFFLINE-", "OK", "Bearer", "keyVersion")
	if _, err := b.RunServiceProbe(ctx, view.Review); err == nil {
		t.Fatal("旧核对值触发第二次请求")
	}
	list, err = b.ListChats(ctx)
	if err != nil || len(list.Sessions) != 1 {
		t.Fatal("没有保留唯一的测试会话")
	}
	count(1)
}

func TestServiceProbeChanged(t *testing.T) {
	ctx := t.Context()
	a, count := liveApp(t, t.TempDir(), "不得展示的合成回答", []string{ServiceProbeQuestion})
	defer closeApp(t, a)
	defer a.Stop()
	enableService(t, a)
	view, err := a.PreviewServiceProbe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.ChangeModelKey(ctx, KeyChange{Slot: "global", Live: true, Revision: 1, Action: "memory", Expected: view.recipient.KeyVersion}); err != nil {
		t.Fatal(err)
	}
	if _, err = a.RunServiceProbe(ctx, view.Review); err == nil {
		t.Fatal("更换凭据后沿用了旧核对值")
	}
	view, err = a.PreviewServiceProbe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c := deepChange()
	c.RequestKey, c.ExpectedRevision = strings.Repeat("7", 32), 1
	c.Profiles.Global.OutputTokens++
	if _, err = a.SetModelSettings(ctx, c); err != nil {
		t.Fatal(err)
	}
	if _, err = a.RunServiceProbe(ctx, view.Review); err == nil {
		t.Fatal("更换参数后沿用了旧核对值")
	}
	count(0)
	view, err = a.PreviewServiceProbe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	result, err := a.RunServiceProbe(ctx, view.Review)
	if err != nil || result.Matched || result.Usage.Count != 1 {
		t.Fatal("回答与预期不符时必须分开报告实收和内容", err)
	}
	ensureOmitted(t, result, "不得展示", "ZHINIAN-OFFLINE-")
	count(1)
}

func TestServiceProbeUncertain(t *testing.T) {
	ctx := t.Context()
	service, closeTLS, err := model.NewServiceTrial(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic(http.ErrAbortHandler)
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer closeTLS()
	a := NewDeepSeek(openApp(t, t.TempDir()).data, service)
	defer closeApp(t, a)
	defer a.Stop()
	enableService(t, a)
	view, err := a.PreviewServiceProbe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.RunServiceProbe(ctx, view.Review); err == nil {
		t.Fatal("中断被报告为成功")
	}
	if _, err = a.PreviewServiceProbe(ctx); err == nil {
		t.Fatal("送达不明时又提供了试调核对值")
	}
	if _, err = a.RunServiceProbe(ctx, view.Review); err == nil {
		t.Fatal("中断后接受了之前的试调")
	}
	if list, e := a.ListChats(ctx); e != nil || len(list.Sessions) != 1 {
		t.Fatal("未能保留唯一的原试调会话")
	}
	if service.Handoffs() != 1 {
		t.Fatal("中断后接管次数不符")
	}
}
