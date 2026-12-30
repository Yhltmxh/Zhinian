package archive

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
)

func TestBackupDistinguishesReadingsAndHistoricalEvidence(t *testing.T) {
	a := openArchive(t, t.TempDir())
	ctx := t.Context()
	initial := chatInput()
	initial.Title = "不许复制的历史标题"
	first, req := saveVersion(t, a, initial, "1")
	next := extend(initial, "允许复制的合成消息")
	next.Title = "本版"
	current, _ := saveVersion(t, a, next, "2")
	read := permitDisk(t, a, req.Root, "3")
	if _, err := a.Readings(ctx, read); err != nil {
		t.Fatal(err)
	}
	permit(t, a, policy.Read, current, "4")
	if _, err := a.Classify(ctx, current, currentHead(t, a), strings.Repeat("9", 32), Category{Project: "只随可读版本导出"}); err != nil {
		t.Fatal(err)
	}
	scope := policy.BackupScope{Sources: req.Root, Target: strings.Repeat("a", 64)}
	want := policy.BackupPermit{Scope: scope, Grant: read}
	if list, err := a.BackupFiles(ctx, want); !errors.Is(err, policy.ErrDenied) || len(list.Files) != 0 {
		t.Fatal("资料库读权变成备份权", err)
	}
	for _, extra := range []bool{false, true} {
		h, err := a.policy.Head()
		if err != nil {
			t.Fatal(err)
		}
		want.Scope.History = extra
		k := "5"
		if extra {
			k = "6"
		}
		want.RequestKey = strings.Repeat(k, 32)
		r, _, err := a.policy.Decide(ctx, policy.LocalCommand{RequestKey: want.RequestKey, ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, Action: policy.Backup, Backup: &want.Scope})
		if err != nil {
			t.Fatal(err)
		}
		want.Grant = r.ID
		list, err := a.BackupFiles(ctx, want)
		if err != nil || len(list.Files) != 2 {
			t.Fatal("单独获准的资料库阅读版未按范围列出", err)
		}
		history, err := a.BackupProtection(ctx, want)
		if extra {
			if err != nil || !bytes.Contains(history, []byte(req.Root)) || bytes.Contains(history, []byte(initial.Title)) {
				t.Fatal("保护记录不符", err)
			}
		} else if history != nil || !errors.Is(err, policy.ErrDenied) {
			t.Fatal("未批准私有区", err)
		}
		if denied, err := a.BackupEvidence(ctx, want, first); denied != nil || !errors.Is(err, policy.ErrDenied) {
			t.Fatal("未批准的旧版原话进入私有副本", err)
		}
		if raw, err := a.BackupCategory(ctx, want, first); raw != nil || !errors.Is(err, policy.ErrDenied) {
			t.Fatal("未授权的旧版导出分类", err)
		}
		cat, err := a.BackupCategory(ctx, want, current)
		if extra && (err != nil || !bytes.Contains(cat, []byte("只随可读版本导出"))) || !extra && (cat != nil || !errors.Is(err, policy.ErrDenied)) {
			t.Fatal("手动分类未按范围备份", err)
		}
		data, err := a.BackupEvidence(ctx, want, current)
		if !extra {
			if data != nil || !errors.Is(err, policy.ErrDenied) {
				t.Fatal("仅有读权就复制私有证据")
			}
			continue
		}
		var saved evidence
		if err != nil || json.Unmarshal(data, &saved) != nil || saved.File.Identity == "" || saved.Ref != current || saved.Input.Messages[0].Text != next.Messages[0].Text ||
			!bytes.Contains(data, []byte("允许复制的合成消息")) || bytes.Contains(data, []byte(initial.Title)) {
			t.Fatal("增量证据、原话或发布映射失真", err)
		}
	}
	rescind(t, a, want.Grant, "7")
	if raw, err := a.BackupCategory(ctx, want, current); raw != nil || !errors.Is(err, policy.ErrDenied) {
		t.Fatal("撤销备份后复制分类")
	}
	if raw, err := a.BackupEvidence(ctx, want, current); raw != nil || !errors.Is(err, policy.ErrDenied) {
		t.Fatal("撤销后仍能取得证据")
	}
}

func TestBackupExcludesCredentialMarkersBeforeJSONEscaping(t *testing.T) {
	for _, text := range []string{`{"api_key":"合成样本"}`, "Authorization\t:\t示例"} {
		a := openArchive(t, t.TempDir())
		in := chatInput()
		in.Messages[0].Text = text
		ref, r := saveVersion(t, a, in, "1")
		permit(t, a, policy.Read, ref, "2")
		permitDisk(t, a, r.Root, "3")
		h, err := a.policy.Head()
		if err != nil {
			t.Fatal(err)
		}
		want := policy.BackupPermit{Scope: policy.BackupScope{Sources: r.Root, Target: strings.Repeat("b", 64), History: true}, RequestKey: strings.Repeat("4", 32)}
		grant, _, err := a.policy.Decide(t.Context(), policy.LocalCommand{RequestKey: want.RequestKey, ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, Action: policy.Backup, Backup: &want.Scope})
		if err != nil {
			t.Fatal(err)
		}
		want.Grant = grant.ID
		if data, err := a.BackupEvidence(t.Context(), want, ref); data != nil || !errors.Is(err, local.ErrBackupExcluded) {
			t.Fatal("凭据标记未在原始文本中核对", err)
		}
	}
}
