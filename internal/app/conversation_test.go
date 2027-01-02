package app

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 旧版只建会话。新入口只允许为刚创建的会话保存和阅读，后续撤权必须独立生效。
func TestConversationFirstSend(t *testing.T) {
	const q = "合成路线 A 步行，B 骑车"
	ctx := t.Context()
	a, check := liveApp(t, t.TempDir(), "收到", []string{q})
	defer closeApp(t, a)
	defer a.Stop()
	enableService(t, a)
	c := ChatStart{Decision: imeDecision(t, a), Mode: "live", Open: true}
	id, err := a.StartChat(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	first, err := a.ChatTurns(ctx, id)
	if err != nil || first.Revision != 0 || first.Head.Revision != c.ExpectedRevision+2 || first.Session.Read == "" || first.Session.Store == "" {
		t.Fatal("首问未取得独立的会话读写凭据", err)
	}
	check(0)
	liveTurn(t, a, id, policy.Ask, q)
	if err = a.runChats(ctx); err != nil {
		t.Fatal(err)
	}
	// 词典等只需选择会话的入口不能顺带取得首问。
	meta, err := a.ListChats(ctx)
	if err != nil || len(meta.Sessions) != 1 || meta.Sessions[0].Title != "" || a.ConfirmDelivery(ctx, meta) != nil {
		t.Fatal("普通会话选择夹带了问答内容", err)
	}
	list, err := a.ChatHistory(ctx)
	if err != nil || a.ConfirmDelivery(ctx, list) != nil {
		t.Fatal("原会话无法恢复")
	}
	encoded, _ := json.Marshal(list)
	if !strings.Contains(string(encoded), q) || strings.Contains(string(encoded), "收到") {
		t.Fatal("可读会话列表只显示首问短句")
	}
	if _, err = a.Revoke(ctx, RevokeCommand{Decision: imeDecision(t, a), Grant: first.Session.Read}); err != nil {
		t.Fatal(err)
	}
	if a.ConfirmDelivery(ctx, list) == nil {
		t.Fatal("旧标题仍能交付")
	}
	if _, err = a.StartChat(ctx, c); err == nil {
		t.Fatal("不能重放新会话命令恢复阅读")
	}
	latest, err := a.ChatHistory(ctx)
	updated, _ := json.Marshal(latest)
	if err != nil || strings.Contains(string(updated), q) || len(latest.Sessions) != 1 || latest.Sessions[0].Read != "" || latest.Sessions[0].Store != first.Session.Store {
		t.Fatal("撤读后仍有标题或恢复了阅读")
	}
	check(1)
}

func TestConversationOnlyInLiveMode(t *testing.T) {
	a := openApp(t, t.TempDir())
	defer closeApp(t, a)
	c := ChatStart{Decision: imeDecision(t, a), Mode: "local", Open: true}
	if _, err := a.StartChat(t.Context(), c); err == nil {
		t.Fatal("离线模式借用正式首问入口")
	}
	if _, err := a.ChatHistory(t.Context()); err == nil {
		t.Fatal("非正式模式不提供首问标题")
	}
	list, err := a.ListChats(t.Context())
	if err != nil || len(list.Sessions) != 0 {
		t.Fatal("离线模式留下了许可")
	}
}

// 标题只是独立导航提示。单个旧首问失联不能放行原会话，也不能牵连其他会话。
func TestConversationMissingTitle(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	data := filepath.Join(root, "data")
	const text = "仅供首轮核对的内容"
	a, check := liveApp(t, data, "合成回复", []string{text})
	defer closeApp(t, a)
	defer a.Stop()
	enableService(t, a)
	first := startSession(t, a, "live")
	job := liveTurn(t, a, first, policy.Ask, text)
	if err := a.runChats(ctx); err != nil {
		t.Fatal(err)
	}
	other := startSession(t, a, "live")
	previous, err := a.ChatHistory(ctx)
	if err != nil || len(previous.Sessions) != 2 {
		t.Fatal("未取得会话标题")
	}
	path := filepath.Join(data, "private", "chat", job.ID)
	if err = os.Rename(path, filepath.Join(root, "unavailable")); err != nil {
		t.Fatal(err)
	}
	if a.ConfirmDelivery(ctx, previous) == nil {
		t.Fatal("仍可交付旧首问")
	}
	list, err := a.ChatHistory(ctx)
	if err != nil || len(list.Sessions) != 2 || a.ConfirmDelivery(ctx, list) != nil {
		t.Fatal("单条标题不可用导致整个列表失效", err)
	}
	for _, s := range list.Sessions {
		if s.Title != "" {
			t.Fatal("仍展示失联首问")
		}
	}
	if _, err = a.ChatTurns(ctx, first); err == nil {
		t.Fatal("仍可读失联轮次")
	}
	if _, err = a.ChatTurns(ctx, other); err != nil {
		t.Fatal("影响独立会话", err)
	}
	check(1)
}
