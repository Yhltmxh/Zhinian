package model

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yhltmxh/Zhinian/internal/local"
)

// 在父进程专用目录中突然退出，不跑清理逻辑，也不人为改写尝试状态。
func interruptCall(t *testing.T, stage string) {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil || !strings.HasPrefix(filepath.Base(dir), "offline-attempt-") {
		t.Fatal("缺少专用目录")
	}
	d := open(t, filepath.Join(dir, "instance"))
	p, q := offlineCase(t, d)
	crash := func(at string) {
		if stage == at {
			os.Exit(74)
		}
	}
	var send Transfer = func(Recipient, string, func(string) error) func(context.Context) Reply {
		if err := os.WriteFile(filepath.Join(dir, "accepted"), []byte("1"), 0600); err != nil {
			t.Fatal(err)
		}
		crash("accepted")
		return func(context.Context) Reply {
			if err := os.WriteFile(filepath.Join(dir, "receipt"), []byte("1"), 0600); err != nil {
				t.Fatal(err)
			}
			return Reply{Finish: "stop", Content: "fixed", Usage: `{"total_tokens":150}`}
		}
	}
	wait, err := call(t.Context(), d, p, q, send, crash)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	crash(received)
	t.Fatal("未在指定步骤强停")
}

func TestOfflineCallHardStop(t *testing.T) {
	if stage := os.Getenv("ZHINIAN_ATTEMPT_STOP"); stage != "" {
		interruptCall(t, stage)
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		at, state         string
		accepted, receipt bool
	}{
		{prepared, notSent, false, false}, {sending, unknown, false, false}, {"accepted", unknown, true, false}, {received, received, true, true},
	} {
		t.Run(x.at, func(t *testing.T) {
			dir, err := os.MkdirTemp(t.TempDir(), "offline-attempt-")
			if err != nil {
				t.Fatal(err)
			}
			c := exec.CommandContext(t.Context(), exe, "-test.run=^TestOfflineCallHardStop$")
			c.Dir = dir
			c.Env = []string{"ZHINIAN_ATTEMPT_STOP=" + x.at}
			for _, key := range []string{"TMPDIR", "TEMP", "TMP", "HOME", "USERPROFILE", "LOCALAPPDATA", "APPDATA"} {
				c.Env = append(c.Env, key+"="+dir)
			}
			err = c.Run()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 74 {
				t.Fatal("未到达强停点", err)
			}
			for range 2 {
				withModelData(t, filepath.Join(dir, "instance"), func(d *local.Data) {
					ids, err := d.SnapshotIDs("attempts")
					if err != nil || len(ids) != 1 {
						t.Fatal("记录未落稳", err)
					}
					a, err := readAttempt(d, ids[0])
					if err != nil {
						t.Fatal(err)
					}
					ref := a.Intent
					if _, err := Recover(d, ref.Job, ref.Approval, id("a")); err != ErrConflict {
						t.Fatal("错配结果能恢复")
					}
					o, err := Recover(d, ref.Job, ref.Approval, ref.Result)
					if err != nil || o.State != x.state || o.Matches("fixed") != x.receipt {
						t.Fatal("恢复误判", o.State, err)
					}
					if v, err := Lookup(d, ref.Job, ref.Approval, ref.Result); err != nil || v != o {
						t.Fatal("查询和恢复分歧")
					}
					if x.state == unknown {
						c := firstIntent()
						c.Evidence = []string{id("9"), ref.Evidence[1]}
						c.Model = "other"
						if _, _, err := prepare(t.Context(), d, c, fixtureGrant(c)); err != ErrPending {
							t.Fatal("重启后换批另发", err)
						}
					}
					report, err := UsageReport(t.Context(), d)
					if err != nil || report.All.Count == 0 != (x.state == notSent) || (report.All.Total.Known == "150") != x.receipt {
						t.Fatal("送达状态与用量不符", err)
					}
				})
			}
			for name, want := range map[string]bool{"accepted": x.accepted, "receipt": x.receipt} {
				_, err := os.Stat(filepath.Join(dir, name))
				if (err == nil) != want || err != nil && !os.IsNotExist(err) {
					t.Fatal("接管或实收不符", err)
				}
			}
		})
	}
}

func TestOfflineResultAndUsageAreIndependent(t *testing.T) {
	for _, x := range []struct{ finish, usage, wantState, wantTotal string }{
		{"limit", `{"total_tokens":0}`, limited, "0"}, {"refused", `{"total_tokens":5}`, rejected, "5"},
		{"timeout", "", unknown, ""}, {"length", `{"total_tokens":30}`, invalid, "30"},
		{"stop", `{"cost":2000}`, received, ""}, {"stop", `{"total_tokens":12}`, received, "12"},
	} {
		d := open(t, t.TempDir())
		p, q := offlineCase(t, d)
		wait, err := Call(t.Context(), d, p, q, Transfer(func(Recipient, string, func(string) error) func(context.Context) Reply {
			return func(context.Context) Reply { return Reply{Finish: x.finish, Usage: x.usage, Content: "fixture"} }
		}))
		if err != nil {
			t.Fatal(err)
		}
		o, err := wait(t.Context())
		if err != nil || o.State != x.wantState {
			t.Fatal(err)
		}
		if o.State == received && x.wantTotal != "" {
			if err := Reject(d, q.Job, q.Approval, o.Result); err != nil {
				t.Fatal(err)
			}
			after, err := Lookup(d, q.Job, q.Approval, o.Result)
			if err != nil || after.Matches("fixture") || after.State != invalid {
				t.Fatal("不合格结果仍可用", err)
			}
		}
		r, err := UsageReport(t.Context(), d)
		if err != nil || r.All.Total.Known != x.wantTotal || r.All.Count != 1 {
			t.Fatal("结果判定改变用量", err)
		}
	}
}
