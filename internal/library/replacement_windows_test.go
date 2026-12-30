package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"github.com/Yhltmxh/Zhinian/internal/local"
	"github.com/Yhltmxh/Zhinian/internal/policy"
	"golang.org/x/sys/windows"
)

// 仅为本测试建立独占的空副本，不改变已有目录或任何真实资料的权限。
func isolatedVault(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "副本")
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sid := user.User.Sid.String()
	sd, err := windows.SecurityDescriptorFromString("O:" + sid + "D:P(A;OICI;FA;;;" + sid + ")")
	if err != nil {
		t.Fatal(err)
	}
	attrs := windows.SecurityAttributes{SecurityDescriptor: sd}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	if err := windows.CreateDirectory(name, &attrs); err != nil {
		t.Fatal(err)
	}
	return path
}

// A-17 只验证文件交接条件。目录阅读和撤销使用真实的 policy，逐文件确认用合成的完整
// 决定替身。此入口只编入测试，不提供真实的接受、自动写入或外部调用能力。
func (l *Library) trialCommit(ctx context.Context, access policy.Access, signed, current local.Replacement, ticket *local.StagedReplacement) (local.Baseline, error) {
	release, err := l.policy.Acquire(ctx, access)
	if err != nil {
		return local.Baseline{}, err
	}
	defer release()
	if current != signed {
		return local.Baseline{}, ErrChanged
	}
	return ticket.Commit(ctx)
}

func TestIsolatedReplacementRechecksDecisionOnNTFS(t *testing.T) {
	for _, change := range []string{"same", "read-revoked", "cancel", "selection", "body", "principal", "note"} {
		t.Run(change, func(t *testing.T) {
			const original = "---\nzn_id: N4\ntags: [TCP]\n---\n# 连接管理\n"
			const reviewed = original + "\n仅本次确认的示例。\n"
			const rel = "网络/连接.md"
			root := isolatedVault(t)
			data := t.TempDir()
			name := putNote(t, root, rel, original)
			l, id := openNotes(t, data, root)
			g := allowNotes(t, l, id, "1")
			access := policy.Access{Action: policy.Read, Grant: g, Source: "markdown", Collection: "vault", Record: id}
			v, err := l.data.OpenVault("")
			if err != nil {
				t.Fatal(err)
			}
			release, err := l.policy.Acquire(t.Context(), access)
			if err != nil {
				t.Fatal(err)
			}
			set, err := v.Markdown(t.Context())
			release()
			if err != nil || len(set.Files) != 1 {
				t.Fatal("未读取合成笔记", err)
			}
			hash := sha256.Sum256([]byte(reviewed))
			signed := local.Replacement{Operation: "O1", Root: id, Note: "N4", Principal: "Local", Decision: "P1", Path: rel, Before: set.Files[0].Base, Digest: hex.EncodeToString(hash[:])}
			current := signed
			release, err = l.policy.Acquire(t.Context(), access)
			if err != nil {
				t.Fatal(err)
			}
			ticket, err := v.StageReplacement(t.Context(), signed, []byte(reviewed))
			release()
			if err != nil {
				t.Fatal(err)
			}
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			want := ErrChanged
			switch change {
			case "same":
				want = nil
			case "cancel":
				stop()
				want = context.Canceled
			case "selection":
				current.Decision = "P2"
			case "body":
				current.Digest = current.Before.Digest
			case "principal":
				current.Principal = "Other"
			case "note":
				current.Note = "N8"
			case "read-revoked":
				h, err := l.policy.Head()
				if err != nil {
					t.Fatal(err)
				}
				_, _, err = l.policy.Decide(t.Context(), policy.LocalCommand{Action: policy.Revoke, Grant: g, ExpectedIdentity: h.Identity, ExpectedRevision: h.Revision, RequestKey: strings.Repeat("2", 32)})
				if err != nil {
					t.Fatal(err)
				}
				want = policy.ErrDenied
			}
			result, err := l.trialCommit(ctx, access, signed, current, ticket)
			if !errors.Is(err, want) {
				t.Fatal("没有按当下的决定执行", err)
			}
			expected := original
			if want == nil {
				if result.Digest != signed.Digest || result.Identity == signed.Before.Identity {
					t.Fatal("缺少实际替换回执")
				}
				expected = reviewed
			} else {
				if result != (local.Baseline{}) {
					t.Fatal("拒绝后却交付了新版本")
				}
				l.data.CommitLock().Lock()
				err = ticket.Discard()
				l.data.CommitLock().Unlock()
				if !errors.Is(err, local.ErrNotReplaced) || errors.Is(err, local.ErrReplacementCleanup) {
					t.Fatal("未能停止旧决定", err)
				}
			}
			b, err := os.ReadFile(name)
			if err != nil || string(b) != expected {
				t.Fatal("磁盘实际内容不符", err)
			}
			if _, err := os.Stat(filepath.Join(data, "private/history/O1/pending")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("暂存未收尾")
			}
		})
	}
}
