package app

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/chat"
	"github.com/Yhltmxh/Zhinian/internal/model"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

// 两代封套都合法，但业务内容并非本轮消息。不可据此清除唯一的原回答。
// 原件恢复前暂停重叠输入。其间若撤权，清理后按已送达却无法取回处理。
func TestIsolatedTurnPublicationEvidence(t *testing.T) {
	for _, step := range []string{policy.Ask, policy.Understand} {
		for _, fault := range []string{"unrelated", "job", "session", "question", "history", "answer", "first", "encoding"} {
			t.Run(step+"/"+fault, func(t *testing.T) {
				root := forceIsolatedStop(t, step, "received")
				ctx, data := t.Context(), filepath.Join(root, "data")
				s := &trialReplies{}
				a, wire, r := reopenTrialTurn(t, root, s)
				job := r.Job.ID
				path, parked := filepath.Join(data, "private", "chat", job), filepath.Join(root, "original")
				first, err := a.data.ReadSnapshot("chat", job)
				var m chat.Record
				if err != nil || first.Revision != 1 || json.Unmarshal(first.Body, &m) != nil {
					t.Fatal("缺少原首代消息", err)
				}
				if err = os.Rename(path, parked); err != nil {
					t.Fatal(err)
				}
				q, answer := stopSample(step)
				m.Answer = answer
				switch fault {
				case "job":
					m.Job = strings.Repeat("f", 64)
				case "session":
					m.Session = strings.Repeat("e", 64)
				case "question":
					m.Question += "别的输入"
				case "history":
					m.History = []string{strings.Repeat("d", 64)}
				case "answer":
					m.Answer = "其他回答"
				case "first":
					m.Question += "其他问题"
					m.Answer = ""
				}
				raw, err := json.Marshal(m)
				if err != nil {
					t.Fatal(err)
				}
				if fault == "unrelated" {
					raw = []byte(`{"unrelated":true}`)
				}
				if fault == "encoding" {
					// 缺省历史与空数组解码成同样的输入，但首代不是签收时可续写的原件。
					raw = []byte(strings.Replace(string(first.Body), `,"history":[]`, "", 1))
					if string(raw) == string(first.Body) {
						t.Fatal("没有改变首代消息")
					}
				}
				rev := uint64(0)
				if fault != "first" && fault != "encoding" {
					if _, err = a.data.SaveSnapshot("chat", job, 0, first.Body); err != nil {
						t.Fatal(err)
					}
					rev = 1
				}
				if _, err = a.data.SaveSnapshot("chat", job, rev, raw); err != nil {
					t.Fatal(err)
				}
				a.checkResponses(ctx)
				out, err := model.Lookup(a.data, job, r.Job.Approval, r.Result)
				if err != nil || !out.Staged || !a.cleanupPending {
					t.Error("异物使有效暂存被清理或跳过待核提示", err)
				}
				enableTestKeys(t, a)
				id := startSession(t, a, "isolated")
				cmd, v := isolatedChatPreview(t, a, id, step, q)
				if !v.Pending || v.Retry != "" {
					t.Error("误把异常消息当作可用结果")
				}
				if _, err = a.SubmitChat(ctx, cmd); err == nil {
					t.Fatal("原回答仍待核时允许直接重发")
				}
				if err = a.runChats(ctx); err != nil {
					t.Error("待核消息阻断其他会话", err)
				}
				revoke := fault == "unrelated" || fault == "question" || fault == "first"
				if revoke {
					revokeIME(t, a, policy.ResponseGrant(r.Job.Approval))
					a.checkResponses(ctx)
					checkCleared(t, data)
					_, v = isolatedChatPreview(t, a, id, step, q)
					if v.Pending || v.Retry == "" {
						t.Error("无法核对原消息却没有重复风险提示")
					}
				}
				got, err := a.data.ReadSnapshot("chat", job)
				if err != nil || got.Revision != rev+1 || string(got.Body) != string(raw) {
					t.Fatal("错误覆盖原现场", err)
				}
				if err = os.Rename(path, filepath.Join(root, "unrelated")); err != nil {
					t.Fatal(err)
				}
				if err = os.Rename(parked, path); err != nil {
					t.Fatal(err)
				}
				for range 2 {
					if err = a.runChats(ctx); err != nil {
						t.Fatal(err)
					}
					a.checkResponses(ctx)
				}
				after, err := a.readChatJob(job)
				if err != nil || a.cleanupPending || revoke && after.Job.State != "restricted" || !revoke && after.Job.State != "completed" {
					t.Fatal("恢复原消息后未按权结算", err, after.Job.State)
				}
				turn, err := a.openTurn(ctx, after, r.Read)
				if err != nil || revoke && turn.Answer != "" || !revoke && turn.Answer != answer {
					t.Fatal("原回答与许可不符", err)
				}
				checkCleared(t, data)
				s.check(t, wire, 0)
			})
		}
	}
}
